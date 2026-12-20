package memory

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
)

// AllowInsecureHTTPEnv opts a deployment into cleartext http to non-loopback
// hosts, for example a private container network.
const AllowInsecureHTTPEnv = "CULLY_ALLOW_INSECURE_HTTP"

// RequireSecureURL rejects cleartext http for credential-bearing clients
// unless the host is loopback or CULLY_ALLOW_INSECURE_HTTP is set.
func RequireSecureURL(u *url.URL) error {
	if u.Scheme == "https" {
		return nil
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(AllowInsecureHTTPEnv))) {
	case "1", "true", "yes":
		return nil
	}
	return fmt.Errorf("refusing cleartext http to %s: use https or set %s=true for a private network", host, AllowInsecureHTTPEnv)
}

// SanitizeTransportError drops the URL (and any credential in it) from a
// net/http error while keeping the cause, and passes context errors through.
func SanitizeTransportError(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}
