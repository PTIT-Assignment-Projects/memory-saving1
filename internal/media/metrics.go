package media

import (
	"github.com/prometheus/client_golang/prometheus"
)

type Metrics struct {
	Jobs          *prometheus.GaugeVec
	OldestQueued  prometheus.Gauge
	JobDuration   *prometheus.HistogramVec
	JobsProcessed *prometheus.CounterVec
}

func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		Jobs: prometheus.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: "kyuc", Name: "jobs",
			Help: "Số job theo trạng thái trong hàng đợi media.",
		}, []string{"status"}),
		OldestQueued: prometheus.NewGauge(prometheus.GaugeOpts{
			Namespace: "kyuc", Name: "oldest_queued_seconds",
			Help: "Thời gian chờ lâu nhất của job đang queued và đến hạn.",
		}),
		JobDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: "kyuc", Name: "job_duration_seconds",
			Help:    "Thời gian xử lý job theo kind và kết quả.",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60},
		}, []string{"kind", "result"}),
		JobsProcessed: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "kyuc", Name: "jobs_processed_total",
			Help: "Số job đã xử lý theo kind và kết quả.",
		}, []string{"kind", "result"}),
	}
	reg.MustRegister(m.Jobs, m.OldestQueued, m.JobDuration, m.JobsProcessed)
	for _, st := range []string{"queued", "running", "done", "dead"} {
		m.Jobs.WithLabelValues(st).Set(0)
	}
	return m
}
