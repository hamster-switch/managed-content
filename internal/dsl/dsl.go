package dsl

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/hamster-switch/managed-content/internal/contract"
)

const SecretWarning = "SECRET_OUTPUT"

var actionPattern = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`)

type Result struct {
	Variables []string
	Warnings  []string
}

func Validate(body string, declared []string) (Result, error) {
	declaredSet := make(map[string]bool, len(declared))
	for _, variable := range declared {
		declaredSet[variable] = true
	}
	result := Result{}
	seen := map[string]bool{}
	insideProviders := false
	matches := actionPattern.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		return result, fmt.Errorf("template contains no DSL actions")
	}
	for _, match := range matches {
		action := strings.TrimSpace(match[1])
		switch action {
		case "#providers":
			if insideProviders {
				return result, fmt.Errorf("nested providers blocks are not supported")
			}
			insideProviders = true
			continue
		case "/providers":
			if !insideProviders {
				return result, fmt.Errorf("providers closing block has no opener")
			}
			insideProviders = false
			continue
		}
		if !contract.AllowedVariables[action] {
			return result, fmt.Errorf("variable %q is outside the closed context", action)
		}
		if strings.HasPrefix(action, "provider.") && !insideProviders {
			return result, fmt.Errorf("variable %q must be inside a providers block", action)
		}
		if !declaredSet[action] {
			return result, fmt.Errorf("template uses undeclared variable %q", action)
		}
		if !seen[action] {
			result.Variables = append(result.Variables, action)
			seen[action] = true
		}
		if action == "subscription.client_credential" {
			result.Warnings = appendUnique(result.Warnings, SecretWarning)
		}
	}
	if insideProviders {
		return result, fmt.Errorf("providers block is not closed")
	}
	if strings.Contains(actionPattern.ReplaceAllString(body, ""), "{{") || strings.Contains(actionPattern.ReplaceAllString(body, ""), "}}") {
		return result, fmt.Errorf("malformed DSL delimiter")
	}
	return result, nil
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}
