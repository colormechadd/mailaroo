package pipeline

import (
	"context"

	"github.com/colormechadd/mailaroo/internal/filterengine"
)

// ApplyFilterRules evaluates user-defined filter rules against the incoming email.
// On match it stores the action in IngestionContext; Finalize applies it.
func ApplyFilterRules(ctx context.Context, p *Pipeline, ictx *IngestionContext) (StepStatus, any, error) {
	rules, err := p.db.GetActiveFilterRulesForMailbox(ctx, ictx.TargetMailboxID)
	if err != nil {
		return StatusError, nil, err
	}
	if len(rules) == 0 {
		return StatusPass, map[string]any{"matched": false}, nil
	}

	msg := ictx.GetParsedMessage()

	engine := &filterengine.RuleEngine{}
	matched, err := engine.MatchAll(rules, msg)
	if err != nil {
		return StatusError, nil, err
	}

	if len(matched) == 0 {
		return StatusPass, map[string]any{"matched": false}, nil
	}

	first := matched[0]
	ictx.MatchedFilterRuleID = &first.ID
	ictx.FilterAction = first.Action

	actions := make([]string, 0, len(matched))
	matchedRules := make([]map[string]any, 0, len(matched))
	for _, r := range matched {
		actions = append(actions, r.Action)
		matchedRules = append(matchedRules, map[string]any{
			"rule_id": r.ID,
			"rule":    r.Name,
			"action":  r.Action,
		})
	}
	ictx.FilterActions = actions

	return StatusPass, map[string]any{
		"matched": true,
		"rule_id": first.ID,
		"rule":    first.Name,
		"action":  first.Action,
		"rules":   matchedRules,
	}, nil
}
