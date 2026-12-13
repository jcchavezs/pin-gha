package changeserror

import "fmt"

// changesError reports that workflow files were changed and --exit-code was set.
type Err struct {
	Files []string
}

func (e *Err) Error() string {
	return fmt.Sprintf("%d workflow file(s) changed", len(e.Files))
}
