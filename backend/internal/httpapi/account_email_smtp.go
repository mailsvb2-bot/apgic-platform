package httpapi

import (
	"context"
	"crypto/tls"
	"errors"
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
		dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}
		conn, err := dialer.DialContext(ctx, "tcp", address)
		if err != nil {
			return err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
		client, err := smtp.NewClient(conn, host)
		if err != nil {
			return err
		}
		defer client.Close()
		if err = client.Auth(smtp.PlainAuth("", username, password, host)); err != nil {
			return err
		}
		if err = client.Mail(from); err != nil {
			return err
		}
		if err = client.Rcpt(recipient); err != nil {
			return err
		}
		writer, err := client.Data()
		if err != nil {
			return err
		}
		_, err = writer.Write([]byte("From: " + from + "\r\nTo: " + recipient + "\r\nSubject: APGIC account verification\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\nAPGIC: " + link + "\r\nLink expires in 20 minutes. If you did not request it, ignore this email.\r\n"))
		if err != nil {
			_ = writer.Close()
			return err
		}
		if err = writer.Close(); err != nil {
			return err
		}
		return client.Quit()
	}
}
