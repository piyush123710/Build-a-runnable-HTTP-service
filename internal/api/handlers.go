package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/piyush123710/Build-a-runnable-HTTP-service/internal/models"
	"github.com/piyush123710/Build-a-runnable-HTTP-service/internal/store"
)

// Server handles all API requests.
type Server struct {
	store *store.Store
}

// NewServer initializes a new API server with the given store.
func NewServer(s *store.Store) *Server {
	return &Server{store: s}
}

// RegisterRoutes sets up all routes on the given ServeMux using Go 1.22+ pattern matching.
func (s *Server) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /request", s.handleRequest)
	mux.HandleFunc("GET /stats", s.handleStats)

	mux.HandleFunc("POST /products", s.handleCreateProduct)
	mux.HandleFunc("GET /products", s.handleListProducts)
	mux.HandleFunc("GET /products/{id}", s.handleGetProduct)
	mux.HandleFunc("POST /products/{id}/media", s.handleAddProductMedia)
}

// --- Helpers ---

func writeJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, errMsg string) {
	writeJSON(w, status, models.ErrorResponse{Error: errMsg})
}

func validateURL(rawURL string) bool {
	if len(rawURL) > 2048 {
		return false
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	// Must be http or https
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	// Host must not be empty
	if parsed.Host == "" {
		return false
	}
	return true
}

func validateURLs(urls []string) error {
	if len(urls) > 20 {
		return fmt.Errorf("exceeded maximum of 20 URLs per array")
	}
	for _, u := range urls {
		trimmed := strings.TrimSpace(u)
		if trimmed == "" {
			return fmt.Errorf("empty URL is invalid")
		}
		if !validateURL(trimmed) {
			return fmt.Errorf("invalid URL structure: '%s' (must start with http:// or https:// and be max 2048 characters)", u)
		}
	}
	return nil
}

// --- Part 1 - Rate Limiting Handlers ---

// handleRequest handles POST /request.
func (s *Server) handleRequest(w http.ResponseWriter, r *http.Request) {
	// Raw check for fields existence
	var raw struct {
		UserID  *string          `json:"user_id"`
		Payload *json.RawMessage `json:"payload"`
	}

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields() // Reject extra unknown fields for strict API safety
	if err := dec.Decode(&raw); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body: "+err.Error())
		return
	}

	if raw.UserID == nil || strings.TrimSpace(*raw.UserID) == "" {
		writeError(w, http.StatusBadRequest, "Missing or empty required field: 'user_id'")
		return
	}

	if raw.Payload == nil {
		writeError(w, http.StatusBadRequest, "Missing required field: 'payload'")
		return
	}

	userID := *raw.UserID

	// Check Rate Limit (concurrency safe)
	if !s.store.Allow(userID) {
		writeError(w, http.StatusTooManyRequests, "Too Many Requests: limit is 5 accepted requests per rolling 1-minute window")
		return
	}

	writeJSON(w, http.StatusCreated, models.SuccessResponse{
		Status:    "accepted",
		Message:   "Request accepted and successfully processed",
		UserID:    userID,
		Timestamp: time.Now(),
	})
}

// handleStats handles GET /stats.
func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	stats := s.store.GetStats()
	writeJSON(w, http.StatusOK, stats)
}

// --- Part 2 - Product Catalog Handlers ---

// handleCreateProduct handles POST /products.
func (s *Server) handleCreateProduct(w http.ResponseWriter, r *http.Request) {
	var raw struct {
		Name      *string  `json:"name"`
		SKU       *string  `json:"sku"`
		ImageURLs []string `json:"image_urls"`
		VideoURLs []string `json:"video_urls"`
	}

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body: "+err.Error())
		return
	}

	if raw.Name == nil || strings.TrimSpace(*raw.Name) == "" {
		writeError(w, http.StatusBadRequest, "Missing or empty required field: 'name'")
		return
	}

	if raw.SKU == nil || strings.TrimSpace(*raw.SKU) == "" {
		writeError(w, http.StatusBadRequest, "Missing or empty required field: 'sku'")
		return
	}

	name := strings.TrimSpace(*raw.Name)
	sku := strings.TrimSpace(*raw.SKU)

	// Validate URLs
	if err := validateURLs(raw.ImageURLs); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid image_urls: "+err.Error())
		return
	}

	if err := validateURLs(raw.VideoURLs); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid video_urls: "+err.Error())
		return
	}

	// Create Product
	product, err := s.store.CreateProduct(name, sku, raw.ImageURLs, raw.VideoURLs)
	if err != nil {
		if err == store.ErrDuplicateSKU {
			writeError(w, http.StatusConflict, fmt.Sprintf("Conflict: a product with sku '%s' already exists", sku))
			return
		}
		writeError(w, http.StatusInternalServerError, "Internal Server Error")
		return
	}

	writeJSON(w, http.StatusCreated, product)
}

// handleListProducts handles GET /products.
func (s *Server) handleListProducts(w http.ResponseWriter, r *http.Request) {
	limitVal := 20
	offsetVal := 0

	q := r.URL.Query()

	if limitStr := q.Get("limit"); limitStr != "" {
		val, err := strconv.Atoi(limitStr)
		if err != nil || val < 0 {
			writeError(w, http.StatusBadRequest, "Query parameter 'limit' must be a non-negative integer")
			return
		}
		if val > 100 {
			val = 100 // Enforce max limit to prevent excessive server stress
		}
		limitVal = val
	}

	if offsetStr := q.Get("offset"); offsetStr != "" {
		val, err := strconv.Atoi(offsetStr)
		if err != nil || val < 0 {
			writeError(w, http.StatusBadRequest, "Query parameter 'offset' must be a non-negative integer")
			return
		}
		offsetVal = val
	}

	// Retrieve paginated list (optimized list that does not fetch full image_urls / video_urls strings)
	products, total := s.store.ListProducts(limitVal, offsetVal)

	type PaginatedResponse struct {
		Products   []models.ProductMetadata `json:"products"`
		Pagination struct {
			Limit  int `json:"limit"`
			Offset int `json:"offset"`
			Total  int `json:"total"`
			Count  int `json:"count"`
		} `json:"pagination"`
	}

	var res PaginatedResponse
	res.Products = products
	res.Pagination.Limit = limitVal
	res.Pagination.Offset = offsetVal
	res.Pagination.Total = total
	res.Pagination.Count = len(products)

	writeJSON(w, http.StatusOK, res)
}

// handleGetProduct handles GET /products/{id}.
func (s *Server) handleGetProduct(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "Missing product ID")
		return
	}

	product, exists := s.store.GetProductDetail(id)
	if !exists {
		writeError(w, http.StatusNotFound, fmt.Sprintf("Product with ID '%s' not found", id))
		return
	}

	writeJSON(w, http.StatusOK, product)
}

// handleAddProductMedia handles POST /products/{id}/media.
func (s *Server) handleAddProductMedia(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "Missing product ID")
		return
	}

	var raw struct {
		ImageURLs []string `json:"image_urls"`
		VideoURLs []string `json:"video_urls"`
	}

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body: "+err.Error())
		return
	}

	if len(raw.ImageURLs) == 0 && len(raw.VideoURLs) == 0 {
		writeError(w, http.StatusBadRequest, "At least one non-empty 'image_urls' or 'video_urls' array is required")
		return
	}

	if err := validateURLs(raw.ImageURLs); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid image_urls: "+err.Error())
		return
	}

	if err := validateURLs(raw.VideoURLs); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid video_urls: "+err.Error())
		return
	}

	// Update product media
	product, exists := s.store.AddProductMedia(id, raw.ImageURLs, raw.VideoURLs)
	if !exists {
		writeError(w, http.StatusNotFound, fmt.Sprintf("Product with ID '%s' not found", id))
		return
	}

	writeJSON(w, http.StatusOK, product)
}
