package rbac

import "time"

func SetMaxPolicyAge(d time.Duration) { maxPolicyAge = d }
