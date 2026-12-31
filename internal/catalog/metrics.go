package catalog

import (
	"github.com/prometheus/client_golang/prometheus"

	"kyuc/internal/platform/storage"
)

type Metrics struct {
	StorageUsed      *prometheus.GaugeVec
	StorageQuota     *prometheus.GaugeVec
	OutboxPending    prometheus.Gauge
	OutboxDeliveries *prometheus.CounterVec
	AssetCompletions prometheus.Counter
}

func NewMetrics(reg prometheus.Registerer, specs []storage.ProviderSpec) *Metrics {
	m := &Metrics{
		StorageUsed: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "kyuc", Name: "storage_used_bytes",
			Help: "Dung lượng đã ghi nhận theo provider (tổng asset_locations).",
		}, []string{"provider"}),
		StorageQuota: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "kyuc", Name: "storage_quota_bytes",
			Help: "Hạn mức miễn phí cấu hình theo provider.",
		}, []string{"provider"}),
		OutboxPending: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: "kyuc", Name: "outbox_pending",
			Help: "Số event outbox chưa được worker nhận.",
		}),
		OutboxDeliveries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "kyuc", Name: "outbox_deliveries_total",
			Help: "Số lần gửi event outbox theo kết quả.",
		}, []string{"result"}),
		AssetCompletions: prometheus.NewCounter(prometheus.CounterOpts{
			Namespace: "kyuc", Name: "asset_completions_total",
			Help: "Số asset được xác nhận upload xong.",
		}),
	}
	reg.MustRegister(m.StorageUsed, m.StorageQuota, m.OutboxPending, m.OutboxDeliveries, m.AssetCompletions)
	for _, s := range specs {
		m.StorageQuota.WithLabelValues(s.Name).Set(float64(s.QuotaBytes))
		m.StorageUsed.WithLabelValues(s.Name).Set(0)
	}
	return m
}
