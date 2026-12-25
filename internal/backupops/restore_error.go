package backupops

import "fmt"

// restoreError is why a restore failed: a Failed code of package backupwork, and
// what the console says with it. detail is foreign text such as the name of an
// extension, need and free are bytes. err is for the journal and holds no secret.
type restoreError struct {
	code, detail string
	err          error
	need, free   int64
}

func (e *restoreError) Error() string { return e.err.Error() }
func (e *restoreError) Unwrap() error { return e.err }

func failed(code string, err error) error { return &restoreError{code: code, err: err} }

func failedf(code, format string, args ...any) error {
	return failed(code, fmt.Errorf(format, args...))
}
