package notifications

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	"strings"
	"time"
)

//go:embed email.html
var emailHTML string

//go:embed email-logo.png
var emailLogo []byte

var emailTemplate = template.Must(template.New("notification").Parse(emailHTML))

type message struct {
	title         string
	chatIcons     string
	site          string
	body          string
	commit        string
	commitSubject string
	guidance      string
	emailSummary  string
	emailNextStep string
	emailAction   string
	panelURL      string
}

func (m message) textBody() string {
	var lines []string
	if m.site != "" {
		lines = append(lines, "Site: "+m.site)
	}
	if m.body != "" {
		lines = append(lines, m.body)
	}
	if m.guidance != "" {
		lines = append(lines, m.guidance)
	}
	body := strings.Join(lines, "\n")
	if m.panelURL == "" {
		return body
	}
	return strings.TrimPrefix(body+"\n\n"+m.panelURL, "\n")
}

func (m message) emailText() string {
	var paragraphs []string
	if m.emailSummary != "" {
		paragraphs = append(paragraphs, m.emailSummary)
	}
	if m.emailNextStep != "" {
		paragraphs = append(paragraphs, m.emailNextStep)
	}
	details := m.body
	if m.commit != "" {
		details += "\nCommit: " + m.commit
		if m.commitSubject != "" {
			details += " - " + m.commitSubject
		}
	}
	if details = strings.TrimPrefix(details, "\n"); details != "" {
		paragraphs = append(paragraphs, details)
	}
	if m.emailAction != "" && m.panelURL != "" {
		paragraphs = append(paragraphs, m.panelURL)
	}
	return strings.Join(paragraphs, "\n\n")
}

func renderEmail(w io.Writer, m message, logoID string) error {
	return emailTemplate.Execute(w, struct {
		Title         string
		Year          int
		Lines         []string
		Commit        string
		CommitSubject string
		Summary       string
		NextStep      string
		ActionLabel   string
		ActionURL     string
		LogoURL       template.URL
	}{
		Title:         m.title,
		Year:          time.Now().Year(),
		Lines:         strings.Split(m.body, "\n"),
		Commit:        m.commit,
		CommitSubject: m.commitSubject,
		Summary:       m.emailSummary,
		NextStep:      m.emailNextStep,
		ActionLabel:   m.emailAction,
		ActionURL:     m.panelURL,
		// An ID created by the MIME composer, independent of notification data.
		LogoURL: template.URL("cid:" + logoID),
	})
}

func composeEmail(from string, msg message) ([]byte, error) {
	var raw bytes.Buffer
	parts := multipart.NewWriter(&raw)
	contentType := mime.FormatMediaType("multipart/alternative", map[string]string{"boundary": parts.Boundary()})
	fmt.Fprintf(&raw, "From: %s\r\nTo: undisclosed-recipients:;\r\nSubject: %s\r\nDate: %s\r\nMIME-Version: 1.0\r\nContent-Type: %s\r\n\r\n",
		from, mime.QEncoding.Encode("UTF-8", "Fluxo - "+msg.title), time.Now().Format(time.RFC1123Z), contentType)

	logoID := "logo." + parts.Boundary() + "@fluxo.local"
	var html bytes.Buffer
	if err := renderEmail(&html, msg, logoID); err != nil {
		return nil, err
	}
	if err := writeEmailTextPart(parts, "text/plain", msg.emailText()+"\n"); err != nil {
		return nil, err
	}

	var rich bytes.Buffer
	related := multipart.NewWriter(&rich)
	if err := writeEmailTextPart(related, "text/html", html.String()); err != nil {
		return nil, err
	}
	logo, err := related.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {"image/png"},
		"Content-ID":                {"<" + logoID + ">"},
		"Content-Disposition":       {"inline"},
		"Content-Transfer-Encoding": {"base64"},
	})
	if err != nil {
		return nil, err
	}
	// A base64 MIME body uses lines of up to 76 characters.
	for start := 0; start < len(emailLogo); start += 57 {
		if _, err := fmt.Fprintf(logo, "%s\r\n", base64.StdEncoding.EncodeToString(emailLogo[start:min(start+57, len(emailLogo))])); err != nil {
			return nil, err
		}
	}
	if err := related.Close(); err != nil {
		return nil, err
	}
	part, err := parts.CreatePart(textproto.MIMEHeader{"Content-Type": {
		mime.FormatMediaType("multipart/related", map[string]string{
			"type": "text/html", "boundary": related.Boundary(),
		}),
	}})
	if err != nil {
		return nil, err
	}
	if _, err := rich.WriteTo(part); err != nil {
		return nil, err
	}
	if err := parts.Close(); err != nil {
		return nil, err
	}
	return raw.Bytes(), nil
}

func writeEmailTextPart(parts *multipart.Writer, mediaType, body string) error {
	writer, err := parts.CreatePart(textproto.MIMEHeader{
		"Content-Type":              {mediaType + "; charset=UTF-8"},
		"Content-Transfer-Encoding": {"quoted-printable"},
	})
	if err != nil {
		return err
	}
	qp := quotedprintable.NewWriter(writer)
	if _, err := io.WriteString(qp, body); err != nil {
		return err
	}
	return qp.Close()
}
