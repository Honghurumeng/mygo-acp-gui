package agyprovider

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var effortToken = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type ReasoningMappingError struct {
	Model string
	Value string
}

func (e *ReasoningMappingError) Error() string {
	return fmt.Sprintf("invalid reasoning effort for %s: %q", e.Model, e.Value)
}

// ValidReasoningValue checks the value format for the selected wire protocol.
// Effort names are supplied by the user, including names a custom endpoint
// introduces. Gemini also supports numeric thinking budgets (at least -1).
func ValidReasoningValue(protocol Protocol, value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	if protocol == ProtocolGemini {
		budget, err := strconv.ParseInt(value, 10, 32)
		if err == nil {
			return budget >= -1
		}
	}
	return effortToken.MatchString(value)
}
