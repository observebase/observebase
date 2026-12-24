package harness

import (
	"log/slog"
	"os"
	"strconv"

	"github.com/observebase/observebase/internal/opaquetoken"
)

const (
	EnvServerURL = "HARNESS_SERVER_URL"
	EnvToken     = "HARNESS_TOKEN"
	EnvSlots     = "HARNESS_SLOTS"
	EnvLogLevel  = "HARNESS_LOG_LEVEL"

	EnvOutboundProxy       = "HARNESS_OUTBOUND_PROXY"
	EnvOutboundProxyBypass = "HARNESS_OUTBOUND_PROXY_BYPASS"

	TokenPrefix = opaquetoken.HarnessTokenPrefix
)

var inheritedEnvNames = []string{"PATH", "HOME", "TZ"}

func childEnv(cfg SupervisorConfig, token string) []string {
	env := []string{
		EnvServerURL + "=" + cfg.ServerURL,
		EnvToken + "=" + token,
		EnvSlots + "=" + strconv.Itoa(cfg.Slots),
		EnvLogLevel + "=" + levelName(cfg.LogLevel),
	}
	if cfg.Proxy != nil {
		env = append(env, EnvOutboundProxy+"="+cfg.Proxy.RevealURL(), EnvOutboundProxyBypass+"="+cfg.Proxy.Bypass())
	}
	for _, name := range inheritedEnvNames {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}

func levelName(level slog.Level) string {
	switch {
	case level < slog.LevelInfo:
		return "debug"
	case level < slog.LevelWarn:
		return "info"
	case level < slog.LevelError:
		return "warn"
	default:
		return "error"
	}
}
