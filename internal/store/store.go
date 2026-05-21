package store

import (
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/piyush123710/Build-a-runnable-HTTP-service/internal/models"
)

var (
	ErrDuplicateSKU = errors.New("duplicate sku")
)

// Store combines RateLimiter and ProductCatalog stores.
type Store struct {
	rateLimitMu sync.Mutex
	userLimits  map[string]*userRateLimit

	productMu    sync.RWMutex
	skuToID      map[string]string
	metadataList []models.ProductMetadata
	metadataMap  map[string]models.ProductMetadata
	mediaMap     map[string]models.ProductMedia
}

type userRateLimit struct {
	acceptedTimes    []time.Time
	rejectedTimes    []time.Time
	rejectCumulative int
}

// NewStore initializes a new in-memory store.
func NewStore() *Store {
	return &Store{
		userLimits:  make(map[string]*userRateLimit),
		skuToID:     make(map[string]string),
		metadataMap: make(map[string]models.ProductMetadata),
		mediaMap:    make(map[string]models.ProductMedia),
	}
}

// --- Part 1 - Rate Limiting Store Actions ---

// Allow checks if the request for a given userID is within the limit (5 per 1-minute rolling window).
// It returns true if accepted, false if rate limited.
func (s *Store) Allow(userID string) bool {
	s.rateLimitMu.Lock()
	defer s.rateLimitMu.Unlock()

	now := time.Now()
	windowStart := now.Add(-1 * time.Minute)

	lim, exists := s.userLimits[userID]
	if !exists {
		lim = &userRateLimit{
			acceptedTimes: []time.Time{},
			rejectedTimes: []time.Time{},
		}
		s.userLimits[userID] = lim
	}

	// Clean up accepted times older than 1 minute
	validAccepted := make([]time.Time, 0, len(lim.acceptedTimes))
	for _, t := range lim.acceptedTimes {
		if t.After(windowStart) {
			validAccepted = append(validAccepted, t)
		}
	}
	lim.acceptedTimes = validAccepted

	// Clean up rejected times older than 1 minute
	validRejected := make([]time.Time, 0, len(lim.rejectedTimes))
	for _, t := range lim.rejectedTimes {
		if t.After(windowStart) {
			validRejected = append(validRejected, t)
		}
	}
	lim.rejectedTimes = validRejected

	// Evaluate rate limit
	if len(lim.acceptedTimes) < 5 {
		lim.acceptedTimes = append(lim.acceptedTimes, now)
		return true
	}

	// Over limit: record rejection
	lim.rejectedTimes = append(lim.rejectedTimes, now)
	lim.rejectCumulative++
	return false
}

// GetStats compiles current stats for all active users and global aggregates.
func (s *Store) GetStats() models.StatsResponse {
	s.rateLimitMu.Lock()
	defer s.rateLimitMu.Unlock()

	now := time.Now()
	windowStart := now.Add(-1 * time.Minute)

	usersStats := make(map[string]models.UserStats)
	var globalStats models.GlobalStats

	for userID, lim := range s.userLimits {
		// Clean up accepted times older than 1 minute
		validAccepted := make([]time.Time, 0, len(lim.acceptedTimes))
		for _, t := range lim.acceptedTimes {
			if t.After(windowStart) {
				validAccepted = append(validAccepted, t)
			}
		}
		lim.acceptedTimes = validAccepted

		// Clean up rejected times older than 1 minute
		validRejected := make([]time.Time, 0, len(lim.rejectedTimes))
		for _, t := range lim.rejectedTimes {
			if t.After(windowStart) {
				validRejected = append(validRejected, t)
			}
		}
		lim.rejectedTimes = validRejected

		acceptedCount := len(lim.acceptedTimes)
		rejectedCount := len(lim.rejectedTimes)

		// Only include users who have had activity or accumulated rejections
		if acceptedCount > 0 || rejectedCount > 0 || lim.rejectCumulative > 0 {
			usersStats[userID] = models.UserStats{
				AcceptedCurrentWindow: acceptedCount,
				RejectedCurrentWindow: rejectedCount,
				RejectedCumulative:    lim.rejectCumulative,
			}

			globalStats.TotalAcceptedCurrentWindow += acceptedCount
			globalStats.TotalRejectedCurrentWindow += rejectedCount
			globalStats.TotalRejectedCumulative += lim.rejectCumulative
		}
	}

	return models.StatsResponse{
		Users:  usersStats,
		Global: globalStats,
	}
}

// --- Part 2 - Product Catalog Store Actions ---

// GenerateUniqueID creates a cryptographically secure unique ID with standard-library.
func GenerateUniqueID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("prod_%x", b)
}

// CreateProduct creates a new product and its media representation.
func (s *Store) CreateProduct(name, sku string, imageURLs, videoURLs []string) (models.ProductDetail, error) {
	s.productMu.Lock()
	defer s.productMu.Unlock()

	if _, exists := s.skuToID[sku]; exists {
		return models.ProductDetail{}, ErrDuplicateSKU
	}

	id := GenerateUniqueID()
	now := time.Now()

	var thumbnail string
	if len(imageURLs) > 0 {
		thumbnail = imageURLs[0]
	}

	// Create metadata (what lists use)
	meta := models.ProductMetadata{
		ID:           id,
		Name:         name,
		SKU:          sku,
		ImageCount:   len(imageURLs),
		VideoCount:   len(videoURLs),
		ThumbnailURL: thumbnail,
		CreatedAt:    now,
	}

	// Create media (stored separately so lists don't load/serialize them)
	media := models.ProductMedia{
		ImageURLs: append([]string(nil), imageURLs...),
		VideoURLs: append([]string(nil), videoURLs...),
	}

	s.skuToID[sku] = id
	s.metadataMap[id] = meta
	s.mediaMap[id] = media
	s.metadataList = append(s.metadataList, meta)

	return models.ProductDetail{
		ID:        id,
		Name:      name,
		SKU:       sku,
		ImageURLs: media.ImageURLs,
		VideoURLs: media.VideoURLs,
		CreatedAt: now,
	}, nil
}

// ListProducts lists products with pagination limit and offset.
// It returns the page items and total count.
func (s *Store) ListProducts(limit, offset int) ([]models.ProductMetadata, int) {
	s.productMu.RLock()
	defer s.productMu.RUnlock()

	total := len(s.metadataList)
	if offset >= total {
		return []models.ProductMetadata{}, total
	}

	end := offset + limit
	if end > total {
		end = total
	}

	// Slice metadata (which does NOT contain image_urls or video_urls arrays)
	sliced := s.metadataList[offset:end]

	// Return a copy of the slice to avoid exposing internal slice sharing
	res := make([]models.ProductMetadata, len(sliced))
	copy(res, sliced)

	return res, total
}

// GetProductDetail retrieves a product with its full media list.
func (s *Store) GetProductDetail(id string) (models.ProductDetail, bool) {
	s.productMu.RLock()
	defer s.productMu.RUnlock()

	meta, exists := s.metadataMap[id]
	if !exists {
		return models.ProductDetail{}, false
	}

	media := s.mediaMap[id]

	return models.ProductDetail{
		ID:        meta.ID,
		Name:      meta.Name,
		SKU:       meta.SKU,
		ImageURLs: media.ImageURLs,
		VideoURLs: media.VideoURLs,
		CreatedAt: meta.CreatedAt,
	}, true
}

// AddProductMedia appends new media URLs to an existing product.
func (s *Store) AddProductMedia(id string, imageURLs, videoURLs []string) (models.ProductDetail, bool) {
	s.productMu.Lock()
	defer s.productMu.Unlock()

	meta, exists := s.metadataMap[id]
	if !exists {
		return models.ProductDetail{}, false
	}

	media := s.mediaMap[id]

	// Append new URLs
	media.ImageURLs = append(media.ImageURLs, imageURLs...)
	media.VideoURLs = append(media.VideoURLs, videoURLs...)

	// Update thumbnail if not previously set and new image is available
	thumbnail := meta.ThumbnailURL
	if thumbnail == "" && len(media.ImageURLs) > 0 {
		thumbnail = media.ImageURLs[0]
	}

	// Update metadata
	meta.ImageCount = len(media.ImageURLs)
	meta.VideoCount = len(media.VideoURLs)
	meta.ThumbnailURL = thumbnail

	s.mediaMap[id] = media
	s.metadataMap[id] = meta

	// Update list item
	for i, item := range s.metadataList {
		if item.ID == id {
			s.metadataList[i] = meta
			break
		}
	}

	return models.ProductDetail{
		ID:        meta.ID,
		Name:      meta.Name,
		SKU:       meta.SKU,
		ImageURLs: media.ImageURLs,
		VideoURLs: media.VideoURLs,
		CreatedAt: meta.CreatedAt,
	}, true
}
