package dsl

import (
	"strings"
	"testing"
)

func TestValidateClosedContextAndWarning(t *testing.T) {
	body := "credential: {{subscription.client_credential}}\n{{#providers}}{{provider.id}}{{/providers}}"
	result, err := Validate(body, []string{"subscription.client_credential", "provider.id"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Warnings) != 1 || result.Warnings[0] != SecretWarning {
		t.Fatalf("unexpected warnings: %#v", result.Warnings)
	}
}

func TestValidateRejectsUnknownAndProviderOutsideBlock(t *testing.T) {
	for _, body := range []string{"{{environment.PATH}}", "{{provider.id}}"} {
		_, err := Validate(body, []string{"provider.id"})
		if err == nil {
			t.Fatalf("expected rejection for %q", body)
		}
	}
}

func TestValidateRejectsMalformedBlock(t *testing.T) {
	_, err := Validate("{{#providers}}{{provider.id}}", []string{"provider.id"})
	if err == nil || !strings.Contains(err.Error(), "not closed") {
		t.Fatalf("expected unclosed block error, got %v", err)
	}
}
