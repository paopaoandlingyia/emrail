package middleware

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelConcurrencyLimit(t *testing.T) {
	require.NoError(t, i18n.Init())
	oldRPM, oldRedis := setting.ModelRequestRateLimitEnabled, common.RedisEnabled
	setting.ModelRequestRateLimitEnabled, common.RedisEnabled = false, false
	t.Cleanup(func() {
		setting.ModelRequestRateLimitEnabled, common.RedisEnabled = oldRPM, oldRedis
		require.NoError(t, setting.UpdateUserConcurrencyLimits("{}"))
	})
	require.NoError(t, setting.UpdateUserConcurrencyLimits(`{"basic":1,"vip":1}`))
	for _, bad := range []string{`null`, `[]`, `{" ":1}`, `{"basic":0}`, `{"basic":1.5}`, `{"basic":100000001}`} {
		require.Error(t, setting.UpdateUserConcurrencyLimits(bad))
	}
	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			if backend == "redis" {
				useRateLimitMiniRedis(t)
			}
			router := gin.New()
			// Issue overlapping requests inside the first handler so the lease is
			// guaranteed to be live without depending on scheduler timing.
			router.GET("/:token", func(c *gin.Context) {
				id := 1
				if c.Query("other") != "" {
					id = 2
				}
				c.Set("id", id)
				common.SetContextKey(c, constant.ContextKeyUserGroup, "basic")
				common.SetContextKey(c, constant.ContextKeyTokenGroup, c.Query("group"))
			}, ModelRequestRateLimit(), func(c *gin.Context) {
				if c.Param("token") == "first" {
					blocked := performRateLimitRequest(router, "/second?group=basic", "127.0.0.1:2")
					assert.Equal(t, http.StatusTooManyRequests, blocked.Code)
					assert.Equal(t, "1", blocked.Header().Get("Retry-After"))
					for _, path := range []string{"/second?other=1", "/second?group=vip", "/second?group=free"} {
						assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, path, "127.0.0.1:3").Code, path)
					}
					c.AbortWithStatus(http.StatusBadGateway)
					return
				}
				c.Status(http.StatusNoContent)
			})
			assert.Equal(t, http.StatusBadGateway, performRateLimitRequest(router, "/first", "127.0.0.1:1").Code)
			assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/second", "127.0.0.1:2").Code)
		})
	}
}

func TestModelConcurrencyRedisLeaseRecovery(t *testing.T) {
	server, client := useRateLimitMiniRedis(t)
	now := time.Unix(1800000000, 0)
	server.SetTime(now)
	ctx := context.Background()
	keys := []string{"shared"}
	reserve := func(action, id string) int {
		result, err := reserveSlot.Run(ctx, client, keys, action, id, slotLease.Milliseconds()).Int()
		require.NoError(t, err)
		return result
	}
	require.Equal(t, 1, reserve("2", "live"))
	require.Equal(t, 1, reserve("2", "crashed"))
	server.SetTime(now.Add(slotLease / 2))
	require.Equal(t, 1, reserve("renew", "live"))
	server.SetTime(now.Add(slotLease))
	assert.Equal(t, 1, reserve("2", "new"))
	assert.Equal(t, 0, reserve("renew", "crashed"))
	assert.Equal(t, 0, reserve("2", "excess"))
}

func TestModelConcurrencyRejectionPreservesRateBudget(t *testing.T) {
	require.NoError(t, i18n.Init())
	enabled, minutes := setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes
	groups, useRedis := setting.ModelRequestRateLimitGroup, common.RedisEnabled
	t.Cleanup(func() {
		setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes = enabled, minutes
		setting.ModelRequestRateLimitGroup, common.RedisEnabled = groups, useRedis
		require.NoError(t, setting.UpdateUserConcurrencyLimits("{}"))
	})
	common.RedisEnabled = false
	setting.ModelRequestRateLimitEnabled, setting.ModelRequestRateLimitDurationMinutes = true, 1
	setting.ModelRequestRateLimitGroup = map[string][2]int{"limited": {2, 2}}
	require.NoError(t, setting.UpdateUserConcurrencyLimits(`{"limited":1}`))
	id := 7200000 + int(modelRateLimitTestUsers.Add(1))
	router := gin.New()
	router.GET("/:step", func(c *gin.Context) {
		c.Set("id", id)
		common.SetContextKey(c, constant.ContextKeyTokenGroup, "limited")
	}, ModelRequestRateLimit(), func(c *gin.Context) {
		if c.Param("step") == "first" {
			blocked := performRateLimitRequest(router, "/overlap", "127.0.0.1:1")
			assert.Equal(t, http.StatusTooManyRequests, blocked.Code)
			assert.Equal(t, "1", blocked.Header().Get("Retry-After"))
		}
		c.Status(http.StatusOK)
	})
	assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/first", "127.0.0.1:1").Code)
	assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/second", "127.0.0.1:1").Code)
	assert.Equal(t, http.StatusTooManyRequests, performRateLimitRequest(router, "/third", "127.0.0.1:1").Code)
	setting.ModelRequestRateLimitEnabled = false
	assert.Equal(t, http.StatusOK, performRateLimitRequest(router, "/after", "127.0.0.1:1").Code)
}
