package models

import "time"

// --- Part 1 - Rate Limiting Models ---

// RequestPayload represents the POST /request payload.
type RequestPayload struct {
	UserID  string      `json:"user_id"`
	Payload interface{} `json:"payload"`
}

// UserStats contains statistics for a specific user.
type UserStats struct {
	AcceptedCurrentWindow int `json:"accepted_current_window"`
	RejectedCurrentWindow int `json:"rejected_current_window"`
	RejectedCumulative    int `json:"rejected_cumulative"`
}

// GlobalStats contains global statistics across all users.
type GlobalStats struct {
	TotalAcceptedCurrentWindow int `json:"total_accepted_current_window"`
	TotalRejectedCurrentWindow int `json:"total_rejected_current_window"`
	TotalRejectedCumulative    int `json:"total_rejected_cumulative"`
}

// StatsResponse is the structure returned by GET /stats.
type StatsResponse struct {
	Users  map[string]UserStats `json:"users"`
	Global GlobalStats          `json:"global"`
}

// --- Part 2 - Product Catalog Models ---

// ProductMetadata represents the basic info of a product for the list view (optimized).
type ProductMetadata struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	SKU          string    `json:"sku"`
	ImageCount   int       `json:"image_count"`
	VideoCount   int       `json:"video_count"`
	ThumbnailURL string    `json:"thumbnail_url"`
	CreatedAt    time.Time `json:"created_at"`
}

// ProductMedia contains the detailed arrays of image and video URLs.
type ProductMedia struct {
	ImageURLs []string `json:"image_urls"`
	VideoURLs []string `json:"video_urls"`
}

// ProductDetail represents the combined detailed product representation.
type ProductDetail struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	SKU       string    `json:"sku"`
	ImageURLs []string  `json:"image_urls"`
	VideoURLs []string  `json:"video_urls"`
	CreatedAt time.Time `json:"created_at"`
}

// CreateProductRequest is the payload structure for POST /products.
type CreateProductRequest struct {
	Name      string   `json:"name"`
	SKU       string   `json:"sku"`
	ImageURLs []string `json:"image_urls"`
	VideoURLs []string `json:"video_urls"`
}

// AddMediaRequest is the payload structure for POST /products/{id}/media.
type AddMediaRequest struct {
	ImageURLs []string `json:"image_urls"`
	VideoURLs []string `json:"video_urls"`
}

// ErrorResponse represents a structured error response.
type ErrorResponse struct {
	Error string `json:"error"`
}

// SuccessResponse represents a standard success confirmation.
type SuccessResponse struct {
	Status    string    `json:"status"`
	Message   string    `json:"message"`
	UserID    string    `json:"user_id,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}
