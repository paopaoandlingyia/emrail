package middleware

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

// HTTPStats 存储HTTP统计信息
type HTTPStats struct {
	activeConnections int64
}

var globalStats = &HTTPStats{}

// StatsMiddleware 统计中间件
func StatsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.URL.Path {
		case "/api/status", "/api/status/test":
			c.Next()
			return
		}
		atomic.AddInt64(&globalStats.activeConnections, 1)
		defer atomic.AddInt64(&globalStats.activeConnections, -1)

		c.Next()
	}
}

// StatsInfo 统计信息结构
type StatsInfo struct {
	ActiveConnections int64 `json:"active_connections"`
}

// GetStats 获取统计信息
func GetStats() StatsInfo {
	return StatsInfo{
		ActiveConnections: atomic.LoadInt64(&globalStats.activeConnections),
	}
}

type InternalStatsResponse struct {
	ActiveConnections int64  `json:"active_connections"`
	StartTime         int64  `json:"start_time"`
	Version           string `json:"version"`
}

// NewInternalStatsServer constructs a loopback-only HTTP server exposing
// read-only runtime stats on GET /stats for container-local drain checks.
func NewInternalStatsServer(addr string) (*http.Server, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return nil, fmt.Errorf("invalid INTERNAL_STATS_ADDR %q: %w", addr, err)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("INTERNAL_STATS_ADDR must bind to an explicit loopback IP (e.g. 127.0.0.1:3001), got %q", addr)
	}
	if port == "" {
		return nil, fmt.Errorf("INTERNAL_STATS_ADDR must specify a port, got %q", addr)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/stats", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		payload, err := common.Marshal(InternalStatsResponse{
			ActiveConnections: GetStats().ActiveConnections,
			StartTime:         common.StartTime,
			Version:           common.Version,
		})
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	})

	return &http.Server{
		Addr:              net.JoinHostPort(ip.String(), port),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      5 * time.Second,
	}, nil
}
