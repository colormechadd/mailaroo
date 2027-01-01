package pipeline

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/emersion/go-msgauth/dkim"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestValidateSenderQuarantinesMultiAddressAndDuplicateFrom(t *testing.T) {
	ctx := context.Background()
	p := &Pipeline{}

	cases := []struct {
		name   string
		raw    string
		reason string
	}{
		{
			name:   "multi-address From header",
			raw:    "From: \"CEO\" <ceo@victim.example>, <a@attacker.example>\r\nSubject: Wire\r\n\r\nBody",
			reason: "multiple addresses in From header",
		},
		{
			name:   "multiple From headers",
			raw:    "From: ceo@victim.example\r\nFrom: a@attacker.example\r\nSubject: Wire\r\n\r\nBody",
			reason: "multiple From headers",
		},
		{
			name:   "malformed From header",
			raw:    "From: not-a-valid-address\r\nSubject: Hi\r\n\r\nBody",
			reason: "malformed From header",
		},
		{
			name:   "blank From header",
			raw:    "From:   \r\nSubject: Hi\r\n\r\nBody",
			reason: "empty From header",
		},
		{
			name:   "malformed message headers",
			raw:    "NotAValidHeaderLineWithoutColon\r\n\r\nBody",
			reason: "malformed message headers",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ictx := &IngestionContext{
				RemoteIP:    net.ParseIP("127.0.0.1"),
				FromAddress: "",
				RawMessage:  []byte(tc.raw),
			}
			status, details, err := ValidateSender(ctx, p, ictx)
			require.NoError(t, err)
			assert.Equal(t, StatusQuarantined, status)
			assert.True(t, ictx.Quarantined)
			res := details.(map[string]any)
			dmarcMap := res["dmarc"].(map[string]any)
			assert.Equal(t, "invalid_from", dmarcMap["status"])
			assert.Equal(t, tc.reason, dmarcMap["error"])
		})
	}
}

func TestCheckHeaderBlockingRulesChecksAllAddressesInMultiFrom(t *testing.T) {
	mdb := new(MockDB)
	mbID := uuid.Must(uuid.NewV7())
	ruleID := uuid.Must(uuid.NewV7())

	mdb.On("IsBlockedByMailboxRules", mock.Anything, mbID, "allowed@other.example").Return(nil, nil).Once()
	mdb.On("IsBlockedByMailboxRules", mock.Anything, mbID, "blocked@evil.example").Return(&models.MailboxBlockRule{
		ID:             ruleID,
		AddressPattern: `^blocked@evil\.example$`,
	}, nil).Once()

	p := &Pipeline{db: mdb}
	ictx := &IngestionContext{
		TargetMailboxID: mbID,
		FromAddress:     "env@sender.example",
		RawMessage:      []byte("From: allowed@other.example, blocked@evil.example\r\nSubject: Test\r\n\r\nBody"),
	}

	status, _, err := CheckHeaderBlockingRules(context.Background(), p, ictx)
	require.NoError(t, err)
	assert.Equal(t, StatusFail, status)
	mdb.AssertExpectations(t)
}

func TestCheckHeaderBlockingRulesChecksDuplicateFromHeaders(t *testing.T) {
	mdb := new(MockDB)
	mbID := uuid.Must(uuid.NewV7())
	ruleID := uuid.Must(uuid.NewV7())

	mdb.On("IsBlockedByMailboxRules", mock.Anything, mbID, "allowed@other.example").Return(nil, nil).Once()
	mdb.On("IsBlockedByMailboxRules", mock.Anything, mbID, "blocked@evil.example").Return(&models.MailboxBlockRule{
		ID:             ruleID,
		AddressPattern: `^blocked@evil\.example$`,
	}, nil).Once()

	p := &Pipeline{db: mdb}
	ictx := &IngestionContext{
		TargetMailboxID: mbID,
		FromAddress:     "env@sender.example",
		RawMessage:      []byte("From: allowed@other.example\r\nFrom: blocked@evil.example\r\nSubject: Test\r\n\r\nBody"),
	}

	status, _, err := CheckHeaderBlockingRules(context.Background(), p, ictx)
	require.NoError(t, err)
	assert.Equal(t, StatusFail, status)
	mdb.AssertExpectations(t)
}

func TestCheckDKIMCapsMaxVerifications(t *testing.T) {
	var b strings.Builder
	for i := 0; i < maxDKIMVerifications+3; i++ {
		b.WriteString("DKIM-Signature: v=1; a=rsa-sha256; d=example.invalid; s=sel; h=from:subject; bh=47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=; b=AAAA\r\n")
	}
	b.WriteString("From: a@example.invalid\r\nSubject: bomb\r\n\r\nbody")

	status, _, err := checkDKIM(context.Background(), []byte(b.String()))
	assert.Equal(t, StatusFail, status)
	assert.ErrorIs(t, err, dkim.ErrTooManySignatures)
}

func TestRateLimitKeyIPv6Bucketing(t *testing.T) {
	ip1 := net.ParseIP("2001:db8:1234:5678::1")
	ip2 := net.ParseIP("2001:db8:1234:5678:ffff:ffff:ffff:ffff")
	ip3 := net.ParseIP("2001:db8:1234:5679::1")

	assert.Equal(t, rateLimitKey(ip1), rateLimitKey(ip2))
	assert.NotEqual(t, rateLimitKey(ip1), rateLimitKey(ip3))
	assert.Equal(t, "203.0.113.5", rateLimitKey(net.ParseIP("::ffff:203.0.113.5")))
}
