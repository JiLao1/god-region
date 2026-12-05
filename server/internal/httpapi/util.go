package httpapi

import "fmt"

func fmtSscan(s string, dst *int) (int, error) { return fmt.Sscan(s, dst) }
