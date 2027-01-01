package pipeline

import (
	"bytes"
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

// CheckHeaderBlockingRules checks if any RFC 5322 From header address (across
// all From header occurrences) is blocked for the target mailbox when it differs
// from the envelope MAIL FROM address.
func CheckHeaderBlockingRules(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
	var rawFromHeaders []string
	if len(ictx.RawMessage) > 0 {
		if msg, err := stdmail.ReadMessage(bytes.NewReader(ictx.RawMessage)); err == nil {
			rawFromHeaders = msg.Header["From"]
		}
	}
	if len(rawFromHeaders) == 0 {
		if parsedFrom := strings.TrimSpace(ictx.GetParsedMessage().From); parsedFrom != "" {
			rawFromHeaders = []string{parsedFrom}
		}
	}
	if len(rawFromHeaders) == 0 {
		return StatusSkipped, nil, nil
	}

	envelopeFrom := strings.TrimSpace(ictx.FromAddress)
	seen := make(map[string]struct{})
	var candidates []string
	addCandidate := func(a string) {
		a = strings.TrimSpace(a)
		if a == "" || strings.EqualFold(a, envelopeFrom) {
			return
		}
		key := strings.ToLower(a)
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		candidates = append(candidates, a)
	}

	for _, rawFrom := range rawFromHeaders {
		rawFrom = strings.TrimSpace(rawFrom)
		if rawFrom == "" {
			continue
		}
		if addrs, err := mimeAddressParser.ParseList(rawFrom); err == nil && len(addrs) > 0 {
			for _, addr := range addrs {
				addCandidate(addr.Address)
			}
		} else {
			addCandidate(rawFrom)
		}
	}

	if len(candidates) == 0 {
		return StatusSkipped, nil, nil
	}

	for _, headerAddr := range candidates {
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
	}

	return StatusPass, map[string]any{
		"blocked":     false,
		"header_from": strings.Join(candidates, ", "),
	}, nil
}
