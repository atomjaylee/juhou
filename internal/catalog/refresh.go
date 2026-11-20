package catalog

import "fmt"

// PartialError means the caller still has usable data. FailedIDs enumerate
// the works whose previous records should be retained, rather than deleted.
type PartialError struct {
	FailedIDs  []int64
	FailedKeys []string
	Err        error
}

func (e *PartialError) Error() string {
	return fmt.Sprintf("%d work(s) not refreshed: %v", len(e.FailedIDs)+len(e.FailedKeys), e.Err)
}

func (e *PartialError) Unwrap() error { return e.Err }
