package config

import "fmt"

const (
	// DefaultWarnTestToSourceRatio triggers a non-blocking audit advisory when
	// test lines exceed this multiple of source lines (for repos with >=10 test files).
	DefaultWarnTestToSourceRatio = 2.5
	// DefaultWarnRegressionFiles triggers a non-blocking audit advisory when
	// standalone *-regression* test files reach this count.
	DefaultWarnRegressionFiles = 3
)

// TestHygieneConfig configures optional non-blocking audit advisories for test-suite health.
type TestHygieneConfig struct {
	WarnTestFiles         *int     `json:"warn_test_files,omitempty"`
	WarnTestToSourceRatio *float64 `json:"warn_test_to_source_ratio,omitempty"`
	WarnRegressionFiles   *int     `json:"warn_regression_files,omitempty"`
}

// TestHygieneWarnTestFiles returns the advisory threshold for total test files (0 disables).
func (c Config) TestHygieneWarnTestFiles() int {
	if c.TestHygiene != nil && c.TestHygiene.WarnTestFiles != nil {
		return *c.TestHygiene.WarnTestFiles
	}
	return 0
}

// TestHygieneWarnRatio returns the advisory test-to-source line ratio threshold (0 disables).
func (c Config) TestHygieneWarnRatio() float64 {
	if c.TestHygiene != nil && c.TestHygiene.WarnTestToSourceRatio != nil {
		return *c.TestHygiene.WarnTestToSourceRatio
	}
	return DefaultWarnTestToSourceRatio
}

// TestHygieneWarnRegressionFiles returns the advisory threshold for standalone regression test files (0 disables).
func (c Config) TestHygieneWarnRegressionFiles() int {
	if c.TestHygiene != nil && c.TestHygiene.WarnRegressionFiles != nil {
		return *c.TestHygiene.WarnRegressionFiles
	}
	return DefaultWarnRegressionFiles
}

func validateTestHygiene(raw *TestHygieneConfig) error {
	if raw == nil {
		return nil
	}
	if raw.WarnTestFiles != nil && *raw.WarnTestFiles < 0 {
		return fmt.Errorf("config: test_hygiene.warn_test_files must be a non-negative integer")
	}
	if raw.WarnTestToSourceRatio != nil && *raw.WarnTestToSourceRatio < 0 {
		return fmt.Errorf("config: test_hygiene.warn_test_to_source_ratio must be non-negative")
	}
	if raw.WarnRegressionFiles != nil && *raw.WarnRegressionFiles < 0 {
		return fmt.Errorf("config: test_hygiene.warn_regression_files must be a non-negative integer")
	}
	return nil
}

func applyTestHygiene(cfg *Config, raw *TestHygieneConfig) error {
	if raw == nil {
		return nil
	}
	if err := validateTestHygiene(raw); err != nil {
		return err
	}
	th := TestHygieneConfig{}
	if raw.WarnTestFiles != nil {
		v := *raw.WarnTestFiles
		th.WarnTestFiles = &v
	}
	if raw.WarnTestToSourceRatio != nil {
		v := *raw.WarnTestToSourceRatio
		th.WarnTestToSourceRatio = &v
	}
	if raw.WarnRegressionFiles != nil {
		v := *raw.WarnRegressionFiles
		th.WarnRegressionFiles = &v
	}
	cfg.TestHygiene = &th
	return nil
}
