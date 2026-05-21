package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/piyush123710/Build-a-runnable-HTTP-service/internal/api"
	"github.com/piyush123710/Build-a-runnable-HTTP-service/internal/models"
	"github.com/piyush123710/Build-a-runnable-HTTP-service/internal/store"
)

func setupTestServer() (*httptest.Server, *store.Store) {
	s := store.NewStore()
	server := api.NewServer(s)
	mux := http.NewServeMux()
	server.RegisterRoutes(mux)
	return httptest.NewServer(mux), s
}

// --- Rate Limiting Tests ---

func TestRateLimiter_Allow(t *testing.T) {
	s := store.NewStore()
	userID := "test-user-1"

	// First 5 requests must be allowed
	for i := 0; i < 5; i++ {
		if !s.Allow(userID) {
			t.Errorf("expected request %d to be allowed", i+1)
		}
	}

	// 6th request must be rejected
	if s.Allow(userID) {
		t.Error("expected 6th request to be blocked by rate limit")
	}

	// Stats should reflect 5 accepted and 1 rejected
	stats := s.GetStats()
	userStat, exists := stats.Users[userID]
	if !exists {
		t.Fatal("user stats not found")
	}
	if userStat.AcceptedCurrentWindow != 5 {
		t.Errorf("expected 5 accepted in current window, got %d", userStat.AcceptedCurrentWindow)
	}
	if userStat.RejectedCurrentWindow != 1 {
		t.Errorf("expected 1 rejected in current window, got %d", userStat.RejectedCurrentWindow)
	}
	if userStat.RejectedCumulative != 1 {
		t.Errorf("expected 1 cumulative rejected, got %d", userStat.RejectedCumulative)
	}
}

func TestRateLimiter_Concurrency(t *testing.T) {
	s := store.NewStore()
	userID := "concurrent-user"
	wg := sync.WaitGroup{}
	numRequests := 100

	// Trigger 100 concurrent requests for the same user
	var acceptedCount int32
	var rejectedCount int32
	var mu sync.Mutex

	for i := 0; i < numRequests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			allowed := s.Allow(userID)
			mu.Lock()
			if allowed {
				acceptedCount++
			} else {
				rejectedCount++
			}
			mu.Unlock()
		}()
	}
	wg.Wait()

	// Rate limiter must strictly accept exactly 5 requests
	if acceptedCount != 5 {
		t.Errorf("expected exactly 5 accepted requests under high concurrency, got %d", acceptedCount)
	}
	if rejectedCount != 95 {
		t.Errorf("expected 95 rejected requests, got %d", rejectedCount)
	}
}

func TestAPI_RequestValidation(t *testing.T) {
	ts, _ := setupTestServer()
	defer ts.Close()

	tests := []struct {
		name       string
		body       string
		expectedSz int
	}{
		{
			name:       "empty body",
			body:       `{}`,
			expectedSz: http.StatusBadRequest,
		},
		{
			name:       "missing user id",
			body:       `{"payload": "test"}`,
			expectedSz: http.StatusBadRequest,
		},
		{
			name:       "empty user id",
			body:       `{"user_id": "", "payload": "test"}`,
			expectedSz: http.StatusBadRequest,
		},
		{
			name:       "missing payload",
			body:       `{"user_id": "user-1"}`,
			expectedSz: http.StatusBadRequest,
		},
		{
			name:       "invalid JSON structure",
			body:       `{"user_id": "user-1", "payload": }`,
			expectedSz: http.StatusBadRequest,
		},
		{
			name:       "valid request",
			body:       `{"user_id": "user-1", "payload": {"foo": "bar"}}`,
			expectedSz: http.StatusCreated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := http.Post(ts.URL+"/request", "application/json", strings.NewReader(tt.body))
			if err != nil {
				t.Fatalf("failed to make POST request: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tt.expectedSz {
				t.Errorf("expected status %d, got %d", tt.expectedSz, resp.StatusCode)
			}
		})
	}
}

// --- Product Catalog Tests ---

func TestAPI_CreateProduct(t *testing.T) {
	ts, _ := setupTestServer()
	defer ts.Close()

	validBody := `{"name": "Fancy Mug", "sku": "MUG-001", "image_urls": ["https://cdn.com/mug1.jpg"], "video_urls": ["https://cdn.com/mug1.mp4"]}`
	resp, err := http.Post(ts.URL+"/products", "application/json", strings.NewReader(validBody))
	if err != nil {
		t.Fatalf("failed to make POST request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", resp.StatusCode)
	}

	var created models.ProductDetail
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("failed to decode product: %v", err)
	}

	if created.ID == "" {
		t.Error("expected non-empty generated ID")
	}
	if created.SKU != "MUG-001" {
		t.Errorf("expected sku MUG-001, got %s", created.SKU)
	}

	// Try creating with duplicate SKU
	respDup, err := http.Post(ts.URL+"/products", "application/json", strings.NewReader(validBody))
	if err != nil {
		t.Fatalf("failed to make POST request: %v", err)
	}
	defer respDup.Body.Close()

	if respDup.StatusCode != http.StatusConflict {
		t.Errorf("expected 409 Conflict for duplicate SKU, got %d", respDup.StatusCode)
	}
}

func TestAPI_CreateProductValidation(t *testing.T) {
	ts, _ := setupTestServer()
	defer ts.Close()

	tests := []struct {
		name       string
		body       string
		expectedSz int
	}{
		{
			name:       "empty name",
			body:       `{"name": "", "sku": "SKU-01"}`,
			expectedSz: http.StatusBadRequest,
		},
		{
			name:       "empty sku",
			body:       `{"name": "Product 1", "sku": ""}`,
			expectedSz: http.StatusBadRequest,
		},
		{
			name:       "invalid image URL protocol",
			body:       `{"name": "Product 1", "sku": "SKU-01", "image_urls": ["ftp://invalid-proto.com/img.jpg"]}`,
			expectedSz: http.StatusBadRequest,
		},
		{
			name:       "too many URLs (exceeds 20)",
			body:       `{"name": "Product 1", "sku": "SKU-01", "image_urls": ["https://cdn.com/1.jpg","https://cdn.com/2.jpg","https://cdn.com/3.jpg","https://cdn.com/4.jpg","https://cdn.com/5.jpg","https://cdn.com/6.jpg","https://cdn.com/7.jpg","https://cdn.com/8.jpg","https://cdn.com/9.jpg","https://cdn.com/10.jpg","https://cdn.com/11.jpg","https://cdn.com/12.jpg","https://cdn.com/13.jpg","https://cdn.com/14.jpg","https://cdn.com/15.jpg","https://cdn.com/16.jpg","https://cdn.com/17.jpg","https://cdn.com/18.jpg","https://cdn.com/19.jpg","https://cdn.com/20.jpg","https://cdn.com/21.jpg"]}`,
			expectedSz: http.StatusBadRequest,
		},
		{
			name:       "URL too long (>2048)",
			body:       fmt.Sprintf(`{"name": "Product 1", "sku": "SKU-01", "image_urls": ["https://cdn.com/%s"]}`, strings.Repeat("a", 2040)),
			expectedSz: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := http.Post(ts.URL+"/products", "application/json", strings.NewReader(tt.body))
			if err != nil {
				t.Fatalf("failed to make POST request: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tt.expectedSz {
				t.Errorf("expected status %d, got %d", tt.expectedSz, resp.StatusCode)
			}
		})
	}
}

func TestAPI_ListProducts_Optimized(t *testing.T) {
	ts, s := setupTestServer()
	defer ts.Close()

	// Seed some products
	for i := 1; i <= 5; i++ {
		_, err := s.CreateProduct(
			fmt.Sprintf("Item %d", i),
			fmt.Sprintf("SKU-%d", i),
			[]string{fmt.Sprintf("https://cdn.com/img%d.jpg", i), "https://cdn.com/extra.jpg"},
			[]string{fmt.Sprintf("https://cdn.com/video%d.mp4", i)},
		)
		if err != nil {
			t.Fatalf("failed to seed product %d: %v", i, err)
		}
	}

	// Request list endpoint
	resp, err := http.Get(ts.URL + "/products?limit=3&offset=0")
	if err != nil {
		t.Fatalf("failed to GET /products: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	// Verify schema and that it does not return the full arrays of URLs
	var listRes struct {
		Products []struct {
			ID           string    `json:"id"`
			Name         string    `json:"name"`
			SKU          string    `json:"sku"`
			ImageCount   int       `json:"image_count"`
			VideoCount   int       `json:"video_count"`
			ThumbnailURL string    `json:"thumbnail_url"`
			CreatedAt    time.Time `json:"created_at"`

			// These fields must be missing or empty in the list response items
			ImageURLs []string `json:"image_urls"`
			VideoURLs []string `json:"video_urls"`
		} `json:"products"`
		Pagination struct {
			Limit  int `json:"limit"`
			Offset int `json:"offset"`
			Total  int `json:"total"`
			Count  int `json:"count"`
		} `json:"pagination"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&listRes); err != nil {
		t.Fatalf("failed to decode list response: %v", err)
	}

	if listRes.Pagination.Total != 5 {
		t.Errorf("expected total 5, got %d", listRes.Pagination.Total)
	}
	if len(listRes.Products) != 3 {
		t.Errorf("expected count 3, got %d", len(listRes.Products))
	}

	// Inspect first item
	item := listRes.Products[0]
	if item.Name != "Item 1" {
		t.Errorf("expected 'Item 1', got '%s'", item.Name)
	}
	if item.ImageCount != 2 {
		t.Errorf("expected 2 image count, got %d", item.ImageCount)
	}
	if item.VideoCount != 1 {
		t.Errorf("expected 1 video count, got %d", item.VideoCount)
	}
	if item.ThumbnailURL != "https://cdn.com/img1.jpg" {
		t.Errorf("expected thumbnail, got %s", item.ThumbnailURL)
	}

	// Verify that the actual full image and video url list arrays were not serialized/returned
	if len(item.ImageURLs) > 0 || len(item.VideoURLs) > 0 {
		t.Error("violation: GET /products list response contains full image_urls or video_urls arrays")
	}
}

func TestAPI_GetProductDetail(t *testing.T) {
	ts, s := setupTestServer()
	defer ts.Close()

	created, err := s.CreateProduct(
		"Detail Desk",
		"DSK-001",
		[]string{"https://cdn.com/d1.jpg", "https://cdn.com/d2.jpg"},
		[]string{"https://cdn.com/d1.mp4"},
	)
	if err != nil {
		t.Fatalf("failed to create product: %v", err)
	}

	// Get detail
	resp, err := http.Get(fmt.Sprintf("%s/products/%s", ts.URL, created.ID))
	if err != nil {
		t.Fatalf("failed to get product: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	var detail models.ProductDetail
	if err := json.NewDecoder(resp.Body).Decode(&detail); err != nil {
		t.Fatalf("failed to decode details: %v", err)
	}

	if len(detail.ImageURLs) != 2 || detail.ImageURLs[0] != "https://cdn.com/d1.jpg" {
		t.Errorf("unexpected image URLs: %v", detail.ImageURLs)
	}
	if len(detail.VideoURLs) != 1 || detail.VideoURLs[0] != "https://cdn.com/d1.mp4" {
		t.Errorf("unexpected video URLs: %v", detail.VideoURLs)
	}

	// Get non-existent
	resp404, err := http.Get(ts.URL + "/products/non-existent-id")
	if err != nil {
		t.Fatalf("failed to get product: %v", err)
	}
	defer resp404.Body.Close()

	if resp404.StatusCode != http.StatusNotFound {
		t.Errorf("expected 404 for unknown product, got %d", resp404.StatusCode)
	}
}

func TestAPI_AddProductMedia(t *testing.T) {
	ts, s := setupTestServer()
	defer ts.Close()

	created, err := s.CreateProduct(
		"Modular Sofa",
		"SOF-001",
		[]string{"https://cdn.com/s1.jpg"},
		[]string{},
	)
	if err != nil {
		t.Fatalf("failed to create product: %v", err)
	}

	// Append media
	body := `{"image_urls": ["https://cdn.com/s2.jpg"], "video_urls": ["https://cdn.com/sofa_tour.mp4"]}`
	resp, err := http.Post(
		fmt.Sprintf("%s/products/%s/media", ts.URL, created.ID),
		"application/json",
		strings.NewReader(body),
	)
	if err != nil {
		t.Fatalf("failed to append media: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}

	var updated models.ProductDetail
	if err := json.NewDecoder(resp.Body).Decode(&updated); err != nil {
		t.Fatalf("failed to decode updated product: %v", err)
	}

	if len(updated.ImageURLs) != 2 || updated.ImageURLs[1] != "https://cdn.com/s2.jpg" {
		t.Errorf("expected 2 image URLs, got %v", updated.ImageURLs)
	}
	if len(updated.VideoURLs) != 1 || updated.VideoURLs[0] != "https://cdn.com/sofa_tour.mp4" {
		t.Errorf("expected 1 video URL, got %v", updated.VideoURLs)
	}

	// Check metadata in list
	metaList, _ := s.ListProducts(10, 0)
	if len(metaList) != 1 {
		t.Fatal("expected 1 metadata product")
	}
	meta := metaList[0]
	if meta.ImageCount != 2 || meta.VideoCount != 1 {
		t.Errorf("metadata not updated correctly: image count %d, video count %d", meta.ImageCount, meta.VideoCount)
	}
}
