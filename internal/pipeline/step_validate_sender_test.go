package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"

	"github.com/emersion/go-msgauth/dmarc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateSender(t *testing.T) {
	ctx := context.Background()
	p := &Pipeline{}

	t.Run("basic check", func(t *testing.T) {
		ictx := &IngestionContext{
			RemoteIP:    net.ParseIP("127.0.0.1"),
			FromAddress: "test@gmail.com",
			RawMessage:  []byte("Subject: Test\n\nNo DKIM here"),
		}
		status, _, err := ValidateSender(ctx, p, ictx)
		assert.NoError(t, err)
		assert.Contains(t, []StepStatus{StatusPass, StatusFail, StatusQuarantined, StatusError}, status)
	})

	t.Run("null envelope sender skips SPF cleanly", func(t *testing.T) {
		ictx := &IngestionContext{
			RemoteIP:    net.ParseIP("127.0.0.1"),
			FromAddress: "",
			RawMessage:  []byte("Subject: Delivery Status Notification\r\n\r\nBounce body"),
		}
		status, details, err := ValidateSender(ctx, p, ictx)
		require.NoError(t, err)
		assert.Contains(t, []StepStatus{StatusPass, StatusQuarantined}, status)

		res := details.(map[string]any)
		spfDetail := res["spf"].(map[string]any)
		assert.Equal(t, "none", spfDetail["result"])
		assert.Equal(t, "null envelope sender", spfDetail["explanation"])
		assert.Nil(t, spfDetail["error"])
	})
}

func TestDomainsAlign(t *testing.T) {
	tests := []struct {
		name         string
		authDomain   string
		headerDomain string
		mode         dmarc.AlignmentMode
		want         bool
	}{
		{
			name:         "exact match relaxed",
			authDomain:   "example.com",
			headerDomain: "example.com",
			mode:         dmarc.AlignmentRelaxed,
			want:         true,
		},
		{
			name:         "exact match strict",
			authDomain:   "example.com.",
			headerDomain: "EXAMPLE.COM",
			mode:         dmarc.AlignmentStrict,
			want:         true,
		},
		{
			name:         "relaxed subdomain auth matches org header",
			authDomain:   "mail.example.com",
			headerDomain: "example.com",
			mode:         dmarc.AlignmentRelaxed,
			want:         true,
		},
		{
			name:         "relaxed sibling subdomains match",
			authDomain:   "bounce.example.co.uk",
			headerDomain: "news.example.co.uk",
			mode:         "", // default relaxed
			want:         true,
		},
		{
			name:         "strict subdomain fails",
			authDomain:   "mail.example.com",
			headerDomain: "example.com",
			mode:         dmarc.AlignmentStrict,
			want:         false,
		},
		{
			name:         "unrelated domains fail",
			authDomain:   "evil.com",
			headerDomain: "example.com",
			mode:         dmarc.AlignmentRelaxed,
			want:         false,
		},
		{
			name:         "empty auth domain fails",
			authDomain:   "",
			headerDomain: "example.com",
			mode:         dmarc.AlignmentRelaxed,
			want:         false,
		},
		{
			name:         "empty header domain fails",
			authDomain:   "example.com",
			headerDomain: "",
			mode:         dmarc.AlignmentRelaxed,
			want:         false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := domainsAlign(tc.authDomain, tc.headerDomain, tc.mode)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestLookupDMARC(t *testing.T) {
	ctx := context.Background()

	t.Run("direct hit", func(t *testing.T) {
		lookupTXT := func(ctx context.Context, name string) ([]string, error) {
			if name == "_dmarc.mail.example.com" {
				return []string{"v=DMARC1; p=reject; adkim=s; aspf=r"}, nil
			}
			return nil, &net.DNSError{IsNotFound: true}
		}

		rec, usedOrg, err := lookupDMARC(ctx, "mail.example.com", lookupTXT)
		require.NoError(t, err)
		require.NotNil(t, rec)
		assert.False(t, usedOrg)
		assert.Equal(t, dmarc.Policy(dmarc.PolicyReject), rec.Policy)
		assert.Equal(t, dmarc.AlignmentStrict, rec.DKIMAlignment)
	})

	t.Run("org domain fallback with subdomain policy", func(t *testing.T) {
		lookupTXT := func(ctx context.Context, name string) ([]string, error) {
			if name == "_dmarc.example.com" {
				return []string{"v=DMARC1; p=none; sp=quarantine"}, nil
			}
			return nil, &net.DNSError{IsNotFound: true}
		}

		rec, usedOrg, err := lookupDMARC(ctx, "sub.mail.example.com", lookupTXT)
		require.NoError(t, err)
		require.NotNil(t, rec)
		assert.True(t, usedOrg)
		assert.Equal(t, dmarc.Policy(dmarc.PolicyNone), rec.Policy)
		assert.Equal(t, dmarc.Policy(dmarc.PolicyQuarantine), rec.SubdomainPolicy)
	})

	t.Run("no policy on subdomain or org domain", func(t *testing.T) {
		lookupTXT := func(ctx context.Context, name string) ([]string, error) {
			return nil, &net.DNSError{IsNotFound: true}
		}

		rec, _, err := lookupDMARC(ctx, "sub.example.com", lookupTXT)
		assert.Nil(t, rec)
		assert.True(t, errors.Is(err, dmarc.ErrNoPolicy))
	})
}

func TestErrString_JSONMarshaling(t *testing.T) {
	payload := map[string]any{
		"nil_err": errString(nil),
		"msg_err": errString(errors.New("dns lookup timed out")),
	}
	b, err := json.Marshal(payload)
	require.NoError(t, err)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(b, &decoded))
	assert.Nil(t, decoded["nil_err"])
	assert.Equal(t, "dns lookup timed out", decoded["msg_err"])
	assert.NotContains(t, string(b), `"msg_err":{}`)
}
