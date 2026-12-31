package storage

import (
	"errors"
	"fmt"
	"strings"
)

var ErrNoSpace = errors.New("storage: no provider has enough free quota")

type ProviderSpec struct {
	Name       string
	Bucket     string
	QuotaBytes int64
}

// Router chọn provider theo thứ tự ưu tiên (primary trước). Khi provider đầu vượt
// soft cap (mặc định 90% hạn mức), ảnh mới tràn sang provider kế tiếp.
type Router struct {
	specs   []ProviderSpec
	softCap float64
}

func NewRouter(specs []ProviderSpec, softCap float64) (*Router, error) {
	if len(specs) == 0 {
		return nil, errors.New("storage router: at least one provider is required")
	}
	if softCap <= 0 || softCap > 1 {
		softCap = 0.9
	}
	seen := map[string]bool{}
	for _, s := range specs {
		if s.Name == "" || s.Bucket == "" {
			return nil, errors.New("storage router: provider name and bucket are required")
		}
		if s.QuotaBytes <= 0 {
			return nil, fmt.Errorf("storage router: provider %s quota must be > 0", s.Name)
		}
		if seen[s.Name] {
			return nil, fmt.Errorf("storage router: duplicate provider %s", s.Name)
		}
		seen[s.Name] = true
	}
	return &Router{specs: specs, softCap: softCap}, nil
}

func (r *Router) Specs() []ProviderSpec { return r.specs }

func (r *Router) SoftCap() float64 { return r.softCap }

func (r *Router) Spec(name string) (ProviderSpec, bool) {
	for _, s := range r.specs {
		if strings.EqualFold(s.Name, name) {
			return s, true
		}
	}
	return ProviderSpec{}, false
}

// Choose trả về provider đầu tiên còn dưới soft cap; nếu tất cả vượt soft cap,
// chọn provider đầu tiên còn dưới hard quota. Hết chỗ → ErrNoSpace.
func (r *Router) Choose(used map[string]int64, need int64) (ProviderSpec, error) {
	if need < 0 {
		need = 0
	}
	for _, s := range r.specs {
		if float64(used[s.Name]+need) <= float64(s.QuotaBytes)*r.softCap {
			return s, nil
		}
	}
	for _, s := range r.specs {
		if used[s.Name]+need <= s.QuotaBytes {
			return s, nil
		}
	}
	return ProviderSpec{}, ErrNoSpace
}

// OriginalKey trả về object key bất biến theo content hash SHA-256.
func OriginalKey(sha256Hex, ext string) string {
	h := strings.ToLower(sha256Hex)
	if len(h) < 4 {
		h = strings.Repeat("0", 4)
	}
	return fmt.Sprintf("originals/sha256/%s/%s/%s.%s", h[0:2], h[2:4], h, ext)
}
