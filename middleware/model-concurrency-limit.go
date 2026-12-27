package middleware

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

var activeModelRequests = make(map[string]int)
var activeModelRequestsMu sync.Mutex

func acquireModelRequestSlot(c *gin.Context, group string, limit int) func() {
	key := fmt.Sprintf("concurrency:model:%d:%s", c.GetInt("id"), group)
	var release func()
	if common.RedisEnabled {
		var err error
		release, err = acquireRedisSlot(c.Request.Context(), common.RDB, key, limit)
		if err != nil {
			logger.LogError(c.Request.Context(), "model concurrency check failed: "+err.Error())
			abortWithOpenAiMessage(c, http.StatusServiceUnavailable, i18n.T(c, i18n.MsgConcurrencyCheckFailed))
			return nil
		}
	} else {
		activeModelRequestsMu.Lock()
		if activeModelRequests[key] < limit {
			activeModelRequests[key]++
			release = func() {
				activeModelRequestsMu.Lock()
				defer activeModelRequestsMu.Unlock()
				activeModelRequests[key]--
				if activeModelRequests[key] == 0 {
					delete(activeModelRequests, key)
				}
			}
		}
		activeModelRequestsMu.Unlock()
	}
	if release == nil {
		c.Header("Retry-After", "1")
		abortWithOpenAiMessage(c, http.StatusTooManyRequests, i18n.T(c, i18n.MsgConcurrencyLimitReached))
	}
	return release
}

const slotLease = 2 * time.Minute
const slotTimeout = 3 * time.Second

// Redis time keeps deadlines consistent across instances. A renewal must never
// reclaim a slot already handed to another request after a process outage.
var reserveSlot = redis.NewScript(`
local now = redis.call('TIME')
local ms = now[1] * 1000 + math.floor(now[2] / 1000)
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', ms)
if ARGV[1] == 'renew' then
  if not redis.call('ZSCORE', KEYS[1], ARGV[2]) then return 0 end
elseif redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[1]) then
  return 0
end
redis.call('ZADD', KEYS[1], ms + tonumber(ARGV[3]), ARGV[2])
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return 1
`)

func acquireRedisSlot(ctx context.Context, client *redis.Client, key string, limit int) (func(), error) {
	if client == nil {
		return nil, errors.New("Redis client not initialized")
	}
	id := common.GetUUID()
	keys := []string{key}
	check, cancel := context.WithTimeout(ctx, slotTimeout)
	allowed, err := reserveSlot.Run(check, client, keys, limit, id, slotLease.Milliseconds()).Int()
	cancel()
	if err != nil || allowed == 0 {
		return nil, err
	}

	// The relay may still be draining after the caller disconnects. Hold the
	// slot until the handler returns, including on abort or panic.
	lifetime, stop := context.WithCancel(context.WithoutCancel(ctx))
	go func() {
		ticker := time.NewTicker(slotLease / 4)
		defer ticker.Stop()
		for {
			select {
			case <-lifetime.Done():
				return
			case <-ticker.C:
				renew, cancel := context.WithTimeout(lifetime, slotTimeout)
				ok, err := reserveSlot.Run(renew, client, keys, "renew", id, slotLease.Milliseconds()).Int()
				cancel()
				if lifetime.Err() != nil {
					return
				}
				if err != nil {
					logger.LogError(ctx, "model concurrency renewal failed: "+err.Error())
					continue
				}
				if ok == 0 {
					logger.LogWarn(ctx, "model concurrency lease expired before completion")
					return
				}
			}
		}
	}()
	return func() {
		stop()
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), slotTimeout)
		defer cancel()
		if err := client.ZRem(cleanup, key, id).Err(); err != nil {
			logger.LogError(ctx, "model concurrency release failed: "+err.Error())
		}
	}, nil
}
