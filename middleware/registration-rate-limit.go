package middleware

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/gin-gonic/gin"
)

// Separate storage: the shared memory limiter can evict keys after just 20 minutes.
var signupLimiter common.InMemoryRateLimiter

// Each admission has its own ID, so rollback never removes another request's slot.
const signupWindowScript = `
local t = redis.call('TIME')
local now = t[1] * 1000 + math.floor(t[2] / 1000)
local window = tonumber(ARGV[2]) * 1000
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - window)
if redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[1]) then
  local first = redis.call('ZRANGE', KEYS[1], 0, 0, 'WITHSCORES')
  return math.ceil((first[2] + window - now) / 1000)
end
redis.call('ZADD', KEYS[1], now, ARGV[3])
redis.call('EXPIRE', KEYS[1], ARGV[2])
return 0
`

func reserveSignupSlot(c *gin.Context, key string, limit, seconds int) func(bool) {
	if !common.RedisEnabled {
		longest := max(common.RegistrationRateLimitDuration, common.EmailVerificationIPDuration, common.EmailVerificationAddressDuration)
		signupLimiter.Init(time.Duration(longest) * time.Second)
		slot := signupLimiter.Reserve(key, limit, int64(seconds))
		if slot == nil {
			writeRateLimited(c, int64(seconds))
			return nil
		}
		return slot.Complete
	}
	rdb := common.RDB
	if rdb == nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return nil
	}
	id := common.GetUUID()
	retry, err := rdb.Eval(c.Request.Context(), signupWindowScript, []string{key}, limit, seconds, id).Int64()
	if err != nil {
		logger.LogError(c.Request.Context(), common.LogText("rate limit check failed (mark=%s): %v", "signup", err))
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return nil
	}
	if retry > 0 {
		writeRateLimited(c, retry)
		return nil
	}
	return func(success bool) {
		if success {
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 2*time.Second)
		defer cancel()
		if err := rdb.ZRem(ctx, key, id).Err(); err != nil {
			logger.LogError(ctx, common.LogText("rate limit check failed (mark=%s): %v", "signup rollback", err))
		}
	}
}

// ReserveRegistration is called immediately before insertion, after validation.
func ReserveRegistration(c *gin.Context) func(bool) {
	return reserveSignupSlot(c, redisIPRateLimitKey("REG", c.ClientIP()), common.RegistrationRateLimit, common.RegistrationRateLimitDuration)
}

// AllowRegistrationEmail counts validated requests, including failed delivery attempts.
func AllowRegistrationEmail(c *gin.Context, email string) bool {
	ip := reserveSignupSlot(c, redisIPRateLimitKey("REG_MAIL", c.ClientIP()), common.EmailVerificationIPLimit, common.EmailVerificationIPDuration)
	if ip == nil {
		return false
	}
	ip(true)
	key := fmt.Sprintf("%s:email:REG_MAIL:%x", redisRateLimitNamespace, common.Sha256Raw([]byte(email)))
	address := reserveSignupSlot(c, key, common.EmailVerificationAddressLimit, common.EmailVerificationAddressDuration)
	if address == nil {
		return false
	}
	address(true)
	return true
}
