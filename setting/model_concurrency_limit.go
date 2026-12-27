package setting

import (
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
)

const GroupUserConcurrencyLimits = "GroupUserConcurrencyLimits"

// Publish a complete immutable snapshot so a failed update leaves live limits intact.
var userConcurrencyLimits atomic.Pointer[map[string]int]

func UserConcurrencyLimit(group string) int {
	limits := userConcurrencyLimits.Load()
	if limits == nil {
		return 0
	}
	return (*limits)[group]
}

func ParseUserConcurrencyLimits(value string) (map[string]int, error) {
	var limits map[string]int
	if err := common.UnmarshalJsonStr(value, &limits); err != nil || limits == nil {
		return nil, common.NewMessage("Invalid JSON format or values out of allowed range")
	}
	for group, limit := range limits {
		if strings.TrimSpace(group) == "" || limit < 1 || limit > 100000000 {
			return nil, common.NewMessage("Invalid JSON format or values out of allowed range")
		}
	}
	return limits, nil
}

func UpdateUserConcurrencyLimits(value string) error {
	limits, err := ParseUserConcurrencyLimits(value)
	if err != nil {
		return err
	}
	userConcurrencyLimits.Store(&limits)
	return nil
}
