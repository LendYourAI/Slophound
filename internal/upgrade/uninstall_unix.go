//go:build !windows

package upgrade

import "fmt"

func defaultScheduleWindowsSelfDelete(_ string) error {
	return fmt.Errorf("windows self-delete is only supported on windows")
}
