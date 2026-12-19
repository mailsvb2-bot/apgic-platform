package httpapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"html"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"strings"
	"time"
)

// NewAccountEmailSender uses authenticated implicit TLS (port 465).
// No plaintext fallback, arbitrary URLs or credential logging.
func NewAccountEmailSender(address, username, password, from string) AccountEmailSender {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "465" || username == "" || password == "" || normalizeAccountEmail(from) != from {
		return nil
	}
	return func(ctx context.Context, recipient, link string) error {
		if normalizeAccountEmail(recipient) != recipient || !strings.HasPrefix(link, "https://apgic.ru/account#") {
			return errors.New("invalid mail envelope")
		}
		return sendAccountSMTP(ctx, address, host, username, password, from, recipient, accountVerificationMessage(from, recipient, link))
	}
}

func accountVerificationMessage(from, recipient, link string) []byte {
	subject, action := "Подтвердите почту APGIC", "Подтвердить email"
	if strings.HasPrefix(link, "https://apgic.ru/account#reset=") {
		subject, action = "Восстановление пароля APGIC", "Восстановить пароль"
	}
	var message bytes.Buffer
	message.WriteString("From: APGIC <" + from + ">\r\nTo: " + recipient + "\r\nSubject: " + mime.BEncoding.Encode("UTF-8", subject) + "\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	q := quotedprintable.NewWriter(&message)
	_, _ = q.Write([]byte(`<!doctype html><html lang="ru"><body style="margin:0;padding:24px;background:#f1f5f8;font-family:Arial,sans-serif;color:#17263a"><div style="max-width:520px;margin:auto;background:#fff;padding:28px;border-radius:12px"><strong style="font-size:24px">APGIC</strong><h1 style="font-size:22px">` + subject + `</h1><p>Чтобы продолжить, нажмите кнопку ниже. Ссылка действует 20 минут. При регистрации откройте письмо в том же браузере или скопируйте ссылку в приложение.</p><p><a style="display:inline-block;padding:14px 22px;background:#185ce8;color:#fff;text-decoration:none;border-radius:8px" href="` + html.EscapeString(link) + `">` + action + `</a></p><p>Если кнопка не работает, скопируйте ссылку:</p><p style="overflow-wrap:anywhere">` + html.EscapeString(link) + `</p><p>Если вы не запрашивали это письмо, просто проигнорируйте его.</p></div></body></html>`))
	_ = q.Close()
	return message.Bytes()
}

// NewWaitlistEmailSender uses the same authenticated TLS transport as account mail.
// A nil error means SMTP acceptance, never recipient delivery.
func NewWaitlistEmailSender(address, username, password, from string) func(context.Context, string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "465" || username == "" || password == "" || normalizeAccountEmail(from) != from {
		return nil
	}
	return func(ctx context.Context, recipient string) error {
		if normalizeAccountEmail(recipient) != recipient {
			return errors.New("invalid mail envelope")
		}
		return retryBeforeSMTPData(ctx, func() error {
			return sendAccountSMTP(ctx, address, host, username, password, from, recipient, waitlistEmailMessage(from, recipient))
		})
	}
}

func waitlistEmailMessage(from, recipient string) []byte {
	var message bytes.Buffer
	message.WriteString("From: APGIC <" + from + ">\r\nTo: " + recipient + "\r\nSubject: " + mime.BEncoding.Encode("UTF-8", "Обновление в APGIC") + "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n")
	q := quotedprintable.NewWriter(&message)
	_, _ = q.Write([]byte("Появилось обновление по вашему запросу. Откройте APGIC, чтобы проверить актуальные варианты: https://apgic.ru/"))
	_ = q.Close()
	return message.Bytes()
}

// smtpBeforeDataError proves that no message body was submitted.
type smtpBeforeDataError struct {
	err error
}

func (e *smtpBeforeDataError) Error() string { return e.err.Error() }
func (e *smtpBeforeDataError) Unwrap() error { return e.err }

// Retry only before DATA, within the original durable dispatch reservation.
// Never retry an uncertain submission or a cancelled operation.
func retryBeforeSMTPData(ctx context.Context, send func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := send()
	var beforeData *smtpBeforeDataError
	if !errors.As(err, &beforeData) || ctx.Err() != nil {
		return err
	}
	return send()
}

func sendAccountSMTP(ctx context.Context, address, host, username, password, from, recipient string, message []byte) error {
	dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return &smtpBeforeDataError{err: err}
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return &smtpBeforeDataError{err: err}
	}
	defer client.Close()
	if err = client.Auth(smtp.PlainAuth("", username, password, host)); err != nil {
		return &smtpBeforeDataError{err: err}
	}
	if err = client.Mail(from); err != nil {
		return &smtpBeforeDataError{err: err}
	}
	if err = client.Rcpt(recipient); err != nil {
		return &smtpBeforeDataError{err: err}
	}
	writer, err := client.Data()
	if err != nil {
		return err
	}
	_, err = writer.Write(message)
	if err != nil {
		_ = writer.Close()
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	// DATA succeeded: a lost QUIT response cannot undo SMTP acceptance.
	_ = client.Quit()
	return nil
}
