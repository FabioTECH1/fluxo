package notifications

import (
	"bufio"
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	certbotLog    = "/var/log/letsencrypt/letsencrypt.log"
	closeToExpiry = 7 * 24 * time.Hour
)

var lineageName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,253}$`)
var renewArgs = regexp.MustCompile(`^\[('(?:renew|--quiet|-q|--no-random-sleep-on-renew)', )*'renew'(, '(?:--quiet|-q|--no-random-sleep-on-renew)')*\]$`)

func (m *Manager) WatchCertificates(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	nextCleanup := time.Time{}
	for ctx.Err() == nil {
		now := time.Now()
		if err := m.checkRenewalFailures(ctx, now, certbotLog, liveCertificateDates); err != nil && ctx.Err() == nil {
			log.Printf("SSL renewal notifications: %v", err)
		}
		if !now.Before(nextCleanup) {
			if _, err := m.db.ExecContext(ctx, `DELETE FROM notification_deliveries
				WHERE done=1 AND created_at < unixepoch()-60*60*24*45`); err != nil && ctx.Err() == nil {
				log.Printf("Notification queue cleanup: %v", err)
			}
			nextCleanup = now.Add(time.Hour)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Certbot writes the original argv and per-lineage failures to its protected
// rotating log. Observe it without changing the native scheduler or its helper.
func parseRenewalFailures(r io.Reader, failures map[string]time.Time) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	renewing := false
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) < 25 {
			continue
		}
		if args, ok := strings.CutPrefix(line[24:], "DEBUG:certbot._internal.main:Arguments: "); ok {
			renewing = renewArgs.MatchString(args)
			continue
		}
		if !renewing {
			continue
		}
		text, ok := strings.CutPrefix(line[24:], "ERROR:certbot._internal.renewal:Failed to renew certificate ")
		if !ok {
			continue
		}
		name, _, ok := strings.Cut(text, " with error:")
		if !ok || !lineageName.MatchString(name) {
			continue
		}
		failedAt, err := time.ParseInLocation("2006-01-02 15:04:05,000", line[:23], time.Local)
		if err == nil && failedAt.After(failures[name]) {
			failures[name] = failedAt
		}
	}
	return scanner.Err()
}

func readRenewalFailures(logPath string) (map[string]time.Time, error) {
	failures := make(map[string]time.Time)
	for i := 0; i <= 5; i++ {
		path := logPath
		if i != 0 {
			path += "." + strconv.Itoa(i)
		}
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		f := os.NewFile(uintptr(fd), path)
		var stat unix.Stat_t
		err = unix.Fstat(fd, &stat)
		if err == nil && stat.Mode&unix.S_IFMT == unix.S_IFREG && stat.Uid == 0 && stat.Mode&0022 == 0 && stat.Size <= 2<<20 {
			err = parseRenewalFailures(io.LimitReader(f, 2<<20), failures)
		}
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	return failures, nil
}

const activeCertificates = `
	FROM certificates c JOIN sites s ON c.site_id=s.id
	WHERE c.provider='letsencrypt' AND COALESCE(s.deletion_status,'')=''
	AND (c.active=1 OR EXISTS(SELECT 1 FROM certificate_domain_bindings b
		WHERE b.certificate_id=c.id AND b.site_id=s.id
		AND NOT EXISTS(SELECT 1 FROM domain_aliases a WHERE a.site_id=b.site_id
			AND a.domain=b.domain COLLATE NOCASE AND a.ssl_disabled=1)))`

func (m *Manager) checkRenewalFailures(ctx context.Context, now time.Time, logPath string, readDates func(string) (certificateDates, error)) error {
	var enabled bool
	if err := m.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM notification_channels WHERE enabled=1)").Scan(&enabled); err != nil || !enabled {
		return err
	}
	failures, err := readRenewalFailures(logPath)
	if err != nil || len(failures) == 0 {
		return err
	}
	return m.queueRenewalFailures(ctx, now, failures, readDates)
}

func (m *Manager) queueRenewalFailures(ctx context.Context, now time.Time, failures map[string]time.Time, readDates func(string) (certificateDates, error)) error {
	rows, err := m.db.QueryContext(ctx, `SELECT c.id,s.id,s.domain,c.domain,COALESCE(c.cert_path,'')`+activeCertificates)
	if err != nil {
		return err
	}
	type certificate struct {
		id, siteID         int64
		site, domain, path string
	}
	var active []certificate
	defer rows.Close()
	for rows.Next() {
		var c certificate
		if err := rows.Scan(&c.id, &c.siteID, &c.site, &c.domain, &c.path); err != nil {
			return err
		}
		active = append(active, c)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range active {
		if filepath.Base(c.path) != "fullchain.pem" || filepath.Dir(filepath.Dir(c.path)) != "/etc/letsencrypt/live" {
			continue
		}
		failed := failures[filepath.Base(filepath.Dir(c.path))]
		if failed.Before(now.Add(-closeToExpiry)) || failed.After(now) {
			continue
		}
		dates, err := readDates(c.path)
		expiry := dates.expires
		if err != nil || expiry.IsZero() || expiry.After(now.Add(closeToExpiry)) || dates.issued.After(failed) {
			continue
		}
		// The live expiry distinguishes a renewed certificate on the same path.
		ref := fmt.Sprintf("ssl:%d:%d", c.id, expiry.Unix())
		status := "Expires"
		if !expiry.After(now) {
			status = "Expired"
		}
		detail := fmt.Sprintf("Certificate: %s\n%s %s UTC", c.domain, status, expiry.UTC().Format("2 Jan 2006, 15:04"))
		_, err = m.db.ExecContext(ctx, `INSERT INTO notification_deliveries(channel,event_key,revision,title,site,detail,path)
			SELECT channel,?,revision,'SSL renewal failed',?,?,? FROM notification_channels
			WHERE enabled=1 AND updated_at <= ? ON CONFLICT(channel,event_key) DO NOTHING`,
			ref, c.site, detail, fmt.Sprintf("/sites/%d/domains/ssl", c.siteID), failed.Unix())
		if err != nil {
			return err
		}
	}
	return nil
}

func currentExpiryAlert(ctx context.Context, db *sql.DB, d delivery) (bool, error) {
	parts := strings.Split(d.key, ":")
	if len(parts) != 3 {
		return false, nil
	}
	id, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return false, nil
	}
	var path string
	err = db.QueryRowContext(ctx, `SELECT COALESCE(c.cert_path,'')`+activeCertificates+" AND c.id=?", id).Scan(&path)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	dates, err := liveCertificateDates(path)
	return err == nil && strconv.FormatInt(dates.expires.Unix(), 10) == parts[2], nil
}

type certificateDates struct{ issued, expires time.Time }

func liveCertificateDates(path string) (certificateDates, error) {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return certificateDates{}, err
	}
	if filepath.Dir(filepath.Dir(path)) != "/etc/letsencrypt/archive" {
		return certificateDates{}, errors.New("certificate is outside the managed archive")
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return certificateDates{}, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<10 {
		return certificateDates{}, errors.New("invalid managed certificate file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 256<<10))
	if err != nil {
		return certificateDates{}, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return certificateDates{}, errors.New("invalid managed certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return certificateDates{}, err
	}
	return certificateDates{issued: cert.NotBefore, expires: cert.NotAfter}, nil
}
