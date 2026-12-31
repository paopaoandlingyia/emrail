package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStatsMiddlewareCountsBusinessRoutesAndSkipsStatusProbes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(StatsMiddleware())

	var seenInBusiness int64
	var seenInStatus int64
	var seenInStatusTest int64

	engine.GET("/api/user/self", func(c *gin.Context) {
		seenInBusiness = GetStats().ActiveConnections
		c.Status(http.StatusOK)
	})
	engine.GET("/api/status", func(c *gin.Context) {
		seenInStatus = GetStats().ActiveConnections
		c.Status(http.StatusOK)
	})
	engine.GET("/api/status/test", func(c *gin.Context) {
		seenInStatusTest = GetStats().ActiveConnections
		c.Status(http.StatusOK)
	})

	baseline := GetStats().ActiveConnections

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/user/self", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, baseline+1, seenInBusiness)
	assert.Equal(t, baseline, GetStats().ActiveConnections)

	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, baseline, seenInStatus)

	rec = httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status/test", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, baseline, seenInStatusTest)
}

func TestNewInternalStatsServerValidationAndHandler(t *testing.T) {
	invalidAddrs := []string{
		":3001",
		"0.0.0.0:3001",
		"[::]:3001",
		"192.168.1.10:3001",
		"localhost:3001",
		"127.0.0.1",
		"127.0.0.1:",
	}
	for _, addr := range invalidAddrs {
		t.Run("reject_"+addr, func(t *testing.T) {
			srv, err := NewInternalStatsServer(addr)
			assert.Error(t, err)
			assert.Nil(t, srv)
		})
	}

	for _, addr := range []string{"127.0.0.1:3001", "[::1]:3001"} {
		t.Run("accept_"+addr, func(t *testing.T) {
			srv, err := NewInternalStatsServer(addr)
			require.NoError(t, err)
			require.NotNil(t, srv)
		})
	}

	srv, err := NewInternalStatsServer("127.0.0.1:3001")
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/stats", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))

	var body InternalStatsResponse
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, GetStats().ActiveConnections, body.ActiveConnections)
	assert.Equal(t, common.StartTime, body.StartTime)
	assert.Equal(t, common.Version, body.Version)

	rec = httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/stats", nil))
	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)

	rec = httptest.NewRecorder()
	srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil))
	assert.Equal(t, http.StatusNotFound, rec.Code)
}
