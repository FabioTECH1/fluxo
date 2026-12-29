// Package installdiag carries fixed installer observations alongside local
// errors. It never interprets error strings or serializes the wrapped error.
package installdiag

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

type observation struct {
	step, cause string
	http        int
	err         error
}

func (e *observation) Error() string { return e.err.Error() }
func (e *observation) Unwrap() error { return e.err }

// At records the operation at its source. A narrower inner observation wins.
func At(err error, step, cause string) error {
	if err == nil {
		return nil
	}
	return &observation{step: step, cause: cause, err: err}
}

func HTTP(err error, status int) error {
	if err == nil || status < 400 || status > 599 {
		return err
	}
	return &observation{cause: "http_error", http: status, err: err}
}

// Classify follows only a single cause. Joined failures must not be presented
// as proof of a particular underlying fault.
func Classify(err error, step, cause string) (string, string, int) {
	status := 0
	for e := err; e != nil; e = errors.Unwrap(e) {
		if d, ok := e.(*observation); ok {
			if d.step != "" {
				step = d.step
			}
			if d.cause != "" {
				cause = d.cause
			}
			if d.http != 0 {
				status = d.http
			}
		}
		if _, joined := e.(interface{ Unwrap() []error }); joined {
			return step, cause, status
		}
	}
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var unknown x509.UnknownAuthorityError
	var op *net.OpError
	var network net.Error
	switch {
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		cause = "storage_full"
	case errors.Is(err, os.ErrPermission):
		cause = "access_denied"
	case errors.Is(err, syscall.EROFS):
		cause = "read_only"
	case errors.As(err, &dns):
		cause = "dns_failed"
	case errors.As(err, &cert), errors.As(err, &unknown):
		cause = "tls_failed"
	case cause == "maintenance_wait" || cause == "scheduler_wait" || cause == "scheduler_ack":
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		if cause == "download_failed" || cause == "registry_failed" {
			cause = "timeout"
		} else {
			cause = "operation_timeout"
		}
	case errors.As(err, &op) && (op.Net == "tcp" || op.Net == "tcp4" || op.Net == "tcp6"):
		cause = "connection_failed"
	}
	return step, cause, status
}

var handoffDir = regexp.MustCompile(`^/run/fluxo-diag\.[a-zA-Z0-9]{10}$`)

// Notify is called only on a CLI failure. sudo closes arbitrary descriptors,
// so use one exclusive entry in the root installer's volatile directory. The
// shell and the reporter independently restrict the vocabulary again.
func Notify(err error, step, cause string) {
	path := os.Getenv("FLUXO_INSTALL_DIAG")
	if err == nil || os.Geteuid() != 0 || !handoffDir.MatchString(path) {
		return
	}
	// Reporting is optional even under a caller-imposed file size limit.
	var limit unix.Rlimit
	if unix.Getrlimit(unix.RLIMIT_FSIZE, &limit) != nil || limit.Cur < 128 {
		return
	}
	dir, e := unix.Open(path, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if e != nil {
		return
	}
	defer unix.Close(dir)
	var st unix.Stat_t
	if unix.Fstat(dir, &st) != nil || st.Uid != 0 || st.Mode&07777 != 0700 {
		return
	}
	step, cause, status := Classify(err, step, cause)
	http := ""
	if status != 0 {
		http = strconv.Itoa(status)
	}
	fd, e := unix.Openat(dir, "result", unix.O_WRONLY|unix.O_CLOEXEC|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW, 0600)
	if e != nil {
		return
	}
	defer unix.Close(fd)
	_, _ = unix.Write(fd, []byte(fmt.Sprintf("%s|%s|%s\n", step, cause, http)))
}
