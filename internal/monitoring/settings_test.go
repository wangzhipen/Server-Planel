package monitoring

import "testing"

func TestValidateSettingsRejectsSecretsInEndpointAndInvalidRetention(t *testing.T) {
	value := DefaultSettings
	value.PrometheusURL = "https://user:password@example.com"
	if err := ValidateSettings(value); err == nil {
		t.Fatal("endpoint credentials must be rejected")
	}
	value.PrometheusURL = "https://prometheus.internal"
	value.RetentionDays = 10
	if err := ValidateSettings(value); err == nil {
		t.Fatal("unsupported retention must be rejected")
	}
}

func TestValidateSettingsRequiresGrafanaURLWhenEnabled(t *testing.T) {
	value := DefaultSettings
	value.GrafanaEnabled = true
	if err := ValidateSettings(value); err == nil {
		t.Fatal("enabled Grafana without URL must be rejected")
	}
}
