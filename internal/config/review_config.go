package config

import "fmt"

// ReviewConfig configures PR review convergence defaults inside .slophound.json.
// Unset fields fall back to defaults via Config accessor methods:
// AllowSameUser -> false, AllowRebaseCarryover -> true, MaxRounds -> 3.
type ReviewConfig struct {
	AllowSameUser        *bool `json:"allow_same_user,omitempty"`
	AllowRebaseCarryover *bool `json:"allow_rebase_carryover,omitempty"`
	MaxRounds            int   `json:"max_rounds,omitempty"`
}

// ReviewAllowSameUser reports whether self-review approvals are allowed by default.
func (c Config) ReviewAllowSameUser() bool {
	if c.Review != nil && c.Review.AllowSameUser != nil {
		return *c.Review.AllowSameUser
	}
	return false
}

// ReviewAllowRebaseCarryover reports whether REBASE-EQUIVALENT approval carryover is enabled by default.
func (c Config) ReviewAllowRebaseCarryover() bool {
	if c.Review != nil && c.Review.AllowRebaseCarryover != nil {
		return *c.Review.AllowRebaseCarryover
	}
	return true
}

// ReviewMaxRounds returns the maximum REQUEST_CHANGES rounds before CIRCUIT-BREAKER (default 3).
// When Review is nil or MaxRounds is 0, it falls back to 3.
func (c Config) ReviewMaxRounds() int {
	if c.Review != nil && c.Review.MaxRounds > 0 {
		return c.Review.MaxRounds
	}
	return 3
}

func applyNonNegativeInt(dst *int, raw *int, field string) error {
	if raw == nil {
		return nil
	}
	if *raw < 0 {
		return fmt.Errorf("config: %s must be a non-negative integer", field)
	}
	*dst = *raw
	return nil
}

func applyVolumeAndReview(cfg *Config, raw rawConfig) error {
	for _, spec := range []struct {
		dst   *int
		raw   *int
		field string
	}{
		{dst: &cfg.MaxFunctionLines, raw: raw.MaxFunctionLines, field: "max_function_lines"},
		{dst: &cfg.UIMaxChangedLines, raw: raw.UIMaxChangedLines, field: "ui_max_changed_lines"},
		{dst: &cfg.MaxTotalChangedLines, raw: raw.MaxTotalChangedLines, field: "max_total_changed_lines"},
		{dst: &cfg.MaxJSXComponentLines, raw: raw.MaxJSXComponentLines, field: "max_jsx_component_lines"},
	} {
		if err := applyNonNegativeInt(spec.dst, spec.raw, spec.field); err != nil {
			return err
		}
	}

	if raw.Review != nil {
		if raw.Review.MaxRounds < 0 {
			return fmt.Errorf("config: review.max_rounds must be a non-negative integer")
		}
		rv := ReviewConfig{MaxRounds: raw.Review.MaxRounds}
		if raw.Review.AllowSameUser != nil {
			v := *raw.Review.AllowSameUser
			rv.AllowSameUser = &v
		}
		if raw.Review.AllowRebaseCarryover != nil {
			v := *raw.Review.AllowRebaseCarryover
			rv.AllowRebaseCarryover = &v
		}
		cfg.Review = &rv
	}
	if err := applyTestHygiene(cfg, raw.TestHygiene); err != nil {
		return err
	}
	return nil
}
