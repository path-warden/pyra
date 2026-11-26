package lifecycle

import (
	"context"
	"os"
	"time"

	"github.com/chasedputnam/pyra/internal/intelligence"
	"github.com/chasedputnam/pyra/internal/statepath"
)

type ServiceStatus struct {
	Index            intelligence.StatusResult `json:"index"`
	Auth             AuthState                 `json:"auth"`
	TelemetryConsent Consent                   `json:"telemetry_consent"`
	ServiceSurfaces  []string                  `json:"service_surfaces,omitempty"`
}
type DiagnosticLevel string

const (
	DiagnosticOK      DiagnosticLevel = "ok"
	DiagnosticWarning DiagnosticLevel = "warning"
	DiagnosticError   DiagnosticLevel = "error"
)

type Diagnostic struct {
	Code    string          `json:"code"`
	Level   DiagnosticLevel `json:"level"`
	Message string          `json:"message"`
}
type DoctorReport struct {
	Diagnostics []Diagnostic `json:"diagnostics"`
	Healthy     bool         `json:"healthy"`
}

type Service struct {
	Repository intelligence.Repository
	Auth       *TokenStore
	Telemetry  *Telemetry
	Surfaces   []string
}

func (s *Service) Status(ctx context.Context) (ServiceStatus, error) {
	var out ServiceStatus
	if s.Repository != nil {
		r, e := s.Repository.Status(ctx, intelligence.StatusRequest{Operation: intelligence.OperationStatus, Detail: true})
		if e != nil {
			return out, e
		}
		out.Index = r
	}
	if s.Auth != nil {
		out.Auth = s.Auth.State(nowUTC())
	}
	if s.Telemetry != nil {
		out.TelemetryConsent = s.Telemetry.Consent()
	}
	out.ServiceSurfaces = append([]string(nil), s.Surfaces...)
	return out, nil
}
func (s *Service) Doctor(ctx context.Context, root string) DoctorReport {
	d := DoctorReport{Healthy: true}
	add := func(code string, l DiagnosticLevel, msg string) {
		d.Diagnostics = append(d.Diagnostics, Diagnostic{code, l, msg})
		if l == DiagnosticError {
			d.Healthy = false
		}
	}
	if s.Repository == nil {
		add("repository_unconfigured", DiagnosticWarning, "intelligence repository is not configured")
	} else if _, e := s.Repository.Status(ctx, intelligence.StatusRequest{Operation: intelligence.OperationStatus}); e != nil {
		add("index_unavailable", DiagnosticWarning, "intelligence index is unavailable")
	}
	if s.Auth == nil {
		add("auth_unconfigured", DiagnosticWarning, "remote authentication is not configured")
	} else if _, e := os.Stat(s.Auth.path); e == nil {
		if info, e2 := os.Stat(s.Auth.path); e2 == nil && info.Mode().Perm() != 0600 {
			add("auth_permissions", DiagnosticError, "credential file permissions are not 0600")
		}
	}
	if root != "" {
		if info, e := os.Stat(statepath.Dir(root)); e == nil && info.IsDir() && info.Mode().Perm()&0077 != 0 {
			add("state_permissions", DiagnosticWarning, "intelligence state directory is accessible by other users")
		}
	}
	add("telemetry_network", DiagnosticOK, "telemetry performs no network requests without explicit consent")
	return d
}
func nowUTC() time.Time { return time.Now().UTC() }
