package pipeline

import (
	"context"
	stdmail "net/mail"
	"strings"
)

// CheckBlockingRules checks if the envelope MAIL FROM address is blocked for the target mailbox.
func CheckBlockingRules(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
	rule, err := p.db.IsBlockedByMailboxRules(ctx, ictx.TargetMailboxID, ictx.FromAddress)
	if err != nil {
		return StatusError, nil, err
	}

	if rule != nil {
		return StatusFail, map[string]any{
			"blocked":         true,
			"rule_id":         rule.ID,
			"address_pattern": rule.AddressPattern,
		}, nil
	}

	return StatusPass, map[string]any{"blocked": false}, nil
}

// CheckHeaderBlockingRules checks if the RFC 5322 From header address is blocked
// for the target mailbox when it differs from the envelope MAIL FROM address.
func CheckHeaderBlockingRules(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
	rawFrom := strings.TrimSpace(ictx.GetParsedMessage().From)
	if rawFrom == "" {
		return StatusSkipped, nil, nil
	}

	addr, err := stdmail.ParseAddress(rawFrom)
	if err != nil {
		return StatusSkipped, nil, nil
	}
	headerAddr := strings.TrimSpace(addr.Address)
	if headerAddr == "" || strings.EqualFold(headerAddr, strings.TrimSpace(ictx.FromAddress)) {
		return StatusSkipped, nil, nil
	}

	rule, err := p.db.IsBlockedByMailboxRules(ctx, ictx.TargetMailboxID, headerAddr)
	if err != nil {
		return StatusError, nil, err
	}

	if rule != nil {
		return StatusFail, map[string]any{
			"blocked":         true,
			"header_from":     headerAddr,
			"rule_id":         rule.ID,
			"address_pattern": rule.AddressPattern,
		}, nil
	}

	return StatusPass, map[string]any{
		"blocked":     false,
		"header_from": headerAddr,
	}, nil
}
