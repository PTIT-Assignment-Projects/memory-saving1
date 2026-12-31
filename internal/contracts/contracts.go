// Package contracts chứa DTO JSON cho giao tiếp nội bộ giữa các service.
// Không import DB hay package service nào để tránh ràng buộc triển khai.
package contracts

import (
	"encoding/json"
	"time"
)

const TopicAssetUploaded = "asset.uploaded"

type Location struct {
	Provider  string `json:"provider"`
	Bucket    string `json:"bucket"`
	ObjectKey string `json:"object_key"`
	Variant   string `json:"variant"`
	SizeBytes int64  `json:"size_bytes"`
}

type Asset struct {
	ID                string     `json:"id"`
	SHA256            string     `json:"sha256"`
	Mime              string     `json:"mime"`
	Ext               string     `json:"ext,omitempty"`
	SizeBytes         int64      `json:"size_bytes"`
	OriginalFilename  string     `json:"original_filename,omitempty"`
	Status            string     `json:"status"`
	TakenAt           *time.Time `json:"taken_at"`
	Camera            *string    `json:"camera,omitempty"`
	GPSLat            *float64   `json:"gps_lat,omitempty"`
	GPSLon            *float64   `json:"gps_lon,omitempty"`
	Width             *int       `json:"width,omitempty"`
	Height            *int       `json:"height,omitempty"`
	VerificationError *string    `json:"verification_error,omitempty"`
	VerifiedAt        *time.Time `json:"verified_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	Locations         []Location `json:"locations,omitempty"`
	URL               string     `json:"url,omitempty"`
	ThumbURL          string     `json:"thumb_url,omitempty"`
}

type ClaimAssetRequest struct {
	SHA256           string `json:"sha256"`
	Mime             string `json:"mime"`
	SizeBytes        int64  `json:"size_bytes"`
	OriginalFilename string `json:"original_filename"`
}

type ClaimAssetResponse struct {
	Asset          Asset    `json:"asset"`
	Location       Location `json:"location"`
	UploadRequired bool     `json:"upload_required"`
}

type CompleteAssetRequest struct {
	SizeBytes int64 `json:"size_bytes"`
}

type AssetResponse struct {
	Asset Asset `json:"asset"`
}

type VerificationRequest struct {
	SHA256OK bool       `json:"sha256_ok"`
	TakenAt  *time.Time `json:"taken_at"`
	Camera   string     `json:"camera"`
	GPSLat   *float64   `json:"gps_lat,omitempty"`
	GPSLon   *float64   `json:"gps_lon,omitempty"`
	Width    int        `json:"width"`
	Height   int        `json:"height"`
	Error    string     `json:"error"`
}

type Place struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Tag struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Memory struct {
	ID        string    `json:"id"`
	Date      string    `json:"date"`
	Note      string    `json:"note"`
	Place     *Place    `json:"place"`
	People    []Person  `json:"people"`
	Tags      []Tag     `json:"tags"`
	Assets    []Asset   `json:"assets"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type CreateMemoryRequest struct {
	ID       string   `json:"id"`
	Date     string   `json:"date"`
	Note     string   `json:"note"`
	Place    string   `json:"place"`
	People   []string `json:"people"`
	Tags     []string `json:"tags"`
	AssetIDs []string `json:"asset_ids"`
}

type MemoryResponse struct {
	Memory Memory `json:"memory"`
}

type DayResponse struct {
	Date     string   `json:"date"`
	Memories []Memory `json:"memories"`
}

type AssetUploadedEvent struct {
	AssetID   string `json:"asset_id"`
	SHA256    string `json:"sha256"`
	Mime      string `json:"mime"`
	SizeBytes int64  `json:"size_bytes"`
	Provider  string `json:"provider"`
	Bucket    string `json:"bucket"`
	ObjectKey string `json:"object_key"`
}

type OutboxEvent struct {
	ID          string          `json:"id"`
	Topic       string          `json:"topic"`
	AggregateID string          `json:"aggregate_id"`
	Payload     json.RawMessage `json:"payload"`
	CreatedAt   time.Time       `json:"created_at"`
}
