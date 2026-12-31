package gateway

import (
	"github.com/prometheus/client_golang/prometheus"
)

type Metrics struct {
	PresignTotal  *prometheus.CounterVec
	CompleteTotal *prometheus.CounterVec
}

func NewMetrics(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		PresignTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "kyuc", Subsystem: "upload", Name: "presign_total",
			Help: "Số lần xin presigned URL upload theo kết quả và provider.",
		}, []string{"result", "provider"}),
		CompleteTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Namespace: "kyuc", Subsystem: "upload", Name: "complete_total",
			Help: "Số lần xác nhận upload xong theo kết quả.",
		}, []string{"result"}),
	}
	reg.MustRegister(m.PresignTotal, m.CompleteTotal)
	return m
}
