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
	Level string
	Value string
}

func (e *ReasoningMappingError) Error() string {
	return fmt.Sprintf("invalid reasoning mapping for %s (%s): %q", e.Model, e.Level, e.Value)
}

// ValidReasoningValue checks the value format for the selected wire protocol.
// The user chooses the values supported by their endpoint and model.
func ValidReasoningValue(protocol Protocol, value string) bool {
	switch protocol {
	case ProtocolOpenAI:
		return effortToken.MatchString(value)
	case ProtocolAnthropic:
		switch value {
		case "off", "low", "medium", "high", "xhigh", "max":
			return true
		}
	default:
		switch strings.ToUpper(value) {
		case "OFF", "MINIMAL", "LOW", "MEDIUM", "HIGH":
			return true
		}
		budget, err := strconv.ParseInt(value, 10, 32)
		return err == nil && budget >= -1
	}
	return false
}
