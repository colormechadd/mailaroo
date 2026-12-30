package templates

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/colormechadd/mailaroo/pkg/models"
)

type pipelineStepInfo struct {
	Title string
	Stage string
}

func pipelineStepMeta(name string) pipelineStepInfo {
	switch name {
	case "ip_block", "check_ip_block":
		return pipelineStepInfo{Title: "IP Blocklist", Stage: "Connect"}
	case "ip_rate_limit", "check_rate_limit":
		return pipelineStepInfo{Title: "Connection Rate Limit", Stage: "Connect"}
	case "rbl", "validate_rbl":
		return pipelineStepInfo{Title: "DNS Blocklist (RBL)", Stage: "Connect"}
	case "from_address_block", "check_blocking_rules":
		return pipelineStepInfo{Title: "Envelope Sender Block Rules", Stage: "RCPT TO"}
	case "validate_sender":
		return pipelineStepInfo{Title: "Sender Authentication", Stage: "Data"}
	case "check_spam":
		return pipelineStepInfo{Title: "Spam Analysis", Stage: "Data"}
	case "from_header_block", "check_header_blocking_rules":
		return pipelineStepInfo{Title: "Header Sender Block Rules", Stage: "Data"}
	case "strip_tracking_pixels":
		return pipelineStepInfo{Title: "Tracking Pixel Protection", Stage: "Data"}
	case "deliver":
		return pipelineStepInfo{Title: "Message Storage & Threading", Stage: "Data"}
	case "parse_dsn":
		return pipelineStepInfo{Title: "Bounce / DSN Detection", Stage: "Data"}
	case "apply_filter_rules":
		return pipelineStepInfo{Title: "Mailbox Filter Rules", Stage: "Data"}
	case "finalize":
		return pipelineStepInfo{Title: "Final Disposition", Stage: "Data"}
	case "notify":
		return pipelineStepInfo{Title: "Real-Time Notification", Stage: "Data"}
	case "classify_email":
		return pipelineStepInfo{Title: "AI Categorization", Stage: "Async"}
	default:
		label := strings.ReplaceAll(name, "_", " ")
		if label == "" {
			label = "Unknown Step"
		}
		return pipelineStepInfo{Title: titleCaseWords(label), Stage: "Pipeline"}
	}
}

func titleCaseWords(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
		}
	}
	return strings.Join(words, " ")
}

type pipelineSummary struct {
	Total           int
	Passed          int
	Quarantined     int
	Failed          int
	Neutral         int
	Skipped         int
	TotalDurationMS int
}

func summarizePipelineSteps(steps []models.IngestionStep) pipelineSummary {
	var s pipelineSummary
	s.Total = len(steps)
	for _, step := range steps {
		s.TotalDurationMS += step.DurationMS
		switch step.Status {
		case "pass":
			s.Passed++
		case "quarantined":
			s.Quarantined++
		case "fail", "error":
			s.Failed++
		case "neutral", "none":
			s.Neutral++
		case "skipped":
			s.Skipped++
		}
	}
	return s
}

func formatDurationMS(ms int) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.2fs", float64(ms)/1000.0)
}

func hasJSONDetails(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && string(trimmed) != "null" && string(trimmed) != "{}"
}

func prettyJSON(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, trimmed, "", "  "); err == nil {
		return buf.String()
	}
	return string(trimmed)
}

func stageBadgeClass(stage string) string {
	switch stage {
	case "Connect":
		return "bg-sky-50 text-sky-700 border-sky-200"
	case "RCPT TO":
		return "bg-indigo-50 text-indigo-700 border-indigo-200"
	case "Data":
		return "bg-purple-50 text-purple-700 border-purple-200"
	case "Async":
		return "bg-fuchsia-50 text-fuchsia-700 border-fuchsia-200"
	default:
		return "bg-gray-50 text-gray-600 border-gray-200"
	}
}

func emailStatusBadgeClass(status string) string {
	switch strings.ToUpper(status) {
	case string(models.StatusInbox):
		return "bg-green-100 text-green-700"
	case string(models.StatusArchived):
		return "bg-blue-100 text-blue-700"
	case string(models.StatusQuarantined):
		return "bg-orange-100 text-orange-700"
	case string(models.StatusDeleted):
		return "bg-red-100 text-red-700"
	default:
		return "bg-gray-100 text-gray-700"
	}
}

func emailStatusLabel(status string) string {
	switch strings.ToUpper(status) {
	case string(models.StatusInbox):
		return "Inbox"
	case string(models.StatusArchived):
		return "Archived"
	case string(models.StatusQuarantined):
		return "Quarantined"
	case string(models.StatusDeleted):
		return "Trash"
	default:
		if status == "" {
			return "Unknown"
		}
		return status
	}
}

// --- Typed step detail structs & parsers ---

type ipBlockDetails struct {
	Blocked bool   `json:"blocked"`
	IP      string `json:"ip"`
	Error   string `json:"error"`
}

func parseIPBlockDetails(raw json.RawMessage) ipBlockDetails {
	var d ipBlockDetails
	_ = json.Unmarshal(raw, &d)
	return d
}

type rblDetails struct {
	Hits  []string `json:"rbl_hits"`
	Error string   `json:"error"`
}

func parseRBLDetails(raw json.RawMessage) rblDetails {
	var d rblDetails
	_ = json.Unmarshal(raw, &d)
	return d
}

type blockRuleDetails struct {
	Blocked        bool   `json:"blocked"`
	HeaderFrom     string `json:"header_from"`
	RuleID         string `json:"rule_id"`
	AddressPattern string `json:"address_pattern"`
	Error          string `json:"error"`
}

func parseBlockRuleDetails(raw json.RawMessage) blockRuleDetails {
	var d blockRuleDetails
	_ = json.Unmarshal(raw, &d)
	return d
}

type spfDetail struct {
	Result      string `json:"result"`
	Explanation string `json:"explanation"`
	Error       string `json:"error"`
}

type dkimDetail struct {
	Domain string `json:"domain"`
	Status string `json:"status"`
	Error  string `json:"error"`
}

type dmarcDetail struct {
	Policy        string `json:"policy"`
	UsedOrgDomain bool   `json:"used_org_domain"`
	Status        string `json:"status"`
	Error         string `json:"error"`
}

type validateSenderDetails struct {
	SPF   *spfDetail   `json:"spf"`
	DKIM  []dkimDetail `json:"dkim"`
	DMARC *dmarcDetail `json:"dmarc"`
	Error string       `json:"error"`
}

func parseValidateSenderDetails(raw json.RawMessage) validateSenderDetails {
	var d validateSenderDetails
	_ = json.Unmarshal(raw, &d)
	return d
}

func authResultBadgeClass(result string) string {
	switch strings.ToLower(result) {
	case "pass", "found":
		return "bg-green-100 text-green-700"
	case "fail", "softfail", "permerror", "reject":
		return "bg-red-100 text-red-700"
	case "quarantine", "temperror":
		return "bg-orange-100 text-orange-700"
	default:
		return "bg-gray-100 text-gray-600"
	}
}

func dkimSummaryStatus(entries []dkimDetail) string {
	if len(entries) == 0 {
		return "none"
	}
	for _, e := range entries {
		if strings.EqualFold(e.Status, "pass") {
			return "pass"
		}
	}
	return "fail"
}

type spamSymbolDetail struct {
	Name        string  `json:"name"`
	Score       float64 `json:"score"`
	Description string  `json:"description"`
}

type spamDetails struct {
	Score         float64            `json:"score"`
	RequiredScore float64            `json:"required_score"`
	Action        string             `json:"action"`
	Symbols       []spamSymbolDetail `json:"symbols"`
	Error         string             `json:"error"`
	HasData       bool
}

func parseSpamDetails(raw json.RawMessage) spamDetails {
	var d spamDetails
	if !hasJSONDetails(raw) {
		return d
	}
	if err := json.Unmarshal(raw, &d); err == nil {
		d.HasData = d.Error == "" && (d.Action != "" || d.RequiredScore > 0 || len(d.Symbols) > 0 || d.Score != 0)
	}
	return d
}

func spamBarPercent(score, required float64) int {
	if score <= 0 {
		return 0
	}
	denom := required
	if denom <= 0 {
		denom = 5.0
	}
	pct := int(math.Round((score / denom) * 100))
	if pct > 100 {
		return 100
	}
	if pct < 4 {
		return 4
	}
	return pct
}

func spamBarColorClass(status string, score, required float64) string {
	if status == "quarantined" || status == "fail" || (required > 0 && score >= required) {
		return "bg-red-500"
	}
	if required > 0 && score >= required*0.6 {
		return "bg-orange-400"
	}
	if score > 0 {
		return "bg-amber-400"
	}
	return "bg-green-500"
}

func spamActionBadgeClass(action string) string {
	switch strings.ToLower(action) {
	case "no action":
		return "bg-green-100 text-green-700"
	case "reject":
		return "bg-red-100 text-red-700"
	case "add header", "rewrite subject", "greylist", "soft reject":
		return "bg-orange-100 text-orange-700"
	default:
		return "bg-gray-100 text-gray-700"
	}
}

func formatSignedScore(score float64) string {
	if score > 0 {
		return fmt.Sprintf("+%.2f", score)
	}
	return fmt.Sprintf("%.2f", score)
}

func symbolScoreClass(score float64) string {
	if score > 0 {
		return "bg-red-50 text-red-700 border-red-200"
	}
	if score < 0 {
		return "bg-green-50 text-green-700 border-green-200"
	}
	return "bg-gray-50 text-gray-600 border-gray-200"
}

type strippedPixelDetail struct {
	Src    string `json:"src"`
	Method string `json:"method"`
}

type trackingPixelDetails struct {
	Removed     int                   `json:"removed"`
	Detected    int                   `json:"detected"`
	Pixels      []strippedPixelDetail `json:"pixels"`
	Note        string                `json:"note"`
	OriginalKey string                `json:"original_key"`
	Error       string                `json:"error"`
}

func parseTrackingPixelDetails(raw json.RawMessage) trackingPixelDetails {
	var d trackingPixelDetails
	_ = json.Unmarshal(raw, &d)
	return d
}

func pixelMethodLabel(method string) string {
	switch method {
	case "dimension":
		return "1×1 Dimension"
	case "style_dimension":
		return "CSS Dimension"
	case "domain":
		return "Tracker Domain"
	default:
		if method == "" {
			return "Detected"
		}
		return titleCaseWords(strings.ReplaceAll(method, "_", " "))
	}
}

type deliverDetails struct {
	EmailID    string `json:"email_id"`
	ThreadID   string `json:"thread_id"`
	StorageKey string `json:"storage_key"`
	Error      string `json:"error"`
}

func parseDeliverDetails(raw json.RawMessage) deliverDetails {
	var d deliverDetails
	_ = json.Unmarshal(raw, &d)
	return d
}

type dsnDetails struct {
	BounceJobID string `json:"bounce_job_id"`
	DSNStatus   string `json:"dsn_status"`
	Diagnostic  string `json:"diagnostic"`
	Error       string `json:"error"`
}

func parseDSNDetails(raw json.RawMessage) dsnDetails {
	var d dsnDetails
	_ = json.Unmarshal(raw, &d)
	return d
}

type matchedFilterRuleDetail struct {
	RuleID string `json:"rule_id"`
	Rule   string `json:"rule"`
	Action string `json:"action"`
}

type filterRulesDetails struct {
	Matched bool                      `json:"matched"`
	RuleID  string                    `json:"rule_id"`
	Rule    string                    `json:"rule"`
	Action  string                    `json:"action"`
	Rules   []matchedFilterRuleDetail `json:"rules"`
	Error   string                    `json:"error"`
}

func parseFilterRulesDetails(raw json.RawMessage) filterRulesDetails {
	var d filterRulesDetails
	_ = json.Unmarshal(raw, &d)
	if d.Matched && len(d.Rules) == 0 && (d.Rule != "" || d.Action != "") {
		d.Rules = []matchedFilterRuleDetail{{
			RuleID: d.RuleID,
			Rule:   d.Rule,
			Action: d.Action,
		}}
	}
	return d
}

func filterActionDisplayLabel(action string) string {
	switch action {
	case models.FilterActionArchive:
		return "Archive"
	case models.FilterActionDelete:
		return "Delete"
	case models.FilterActionMarkRead:
		return "Mark as Read"
	case models.FilterActionStar:
		return "Star"
	case models.FilterActionQuarantine:
		return "Quarantine"
	default:
		return titleCaseWords(strings.ReplaceAll(action, "_", " "))
	}
}

type finalizeDetails struct {
	Status string `json:"status"`
	Error  string `json:"error"`
}

func parseFinalizeDetails(raw json.RawMessage) finalizeDetails {
	var d finalizeDetails
	_ = json.Unmarshal(raw, &d)
	return d
}

type classifyDetails struct {
	Category      string             `json:"category"`
	Confidence    *float64           `json:"confidence"`
	Probabilities map[string]float64 `json:"probabilities"`
	RawResponse   string             `json:"raw_response"`
	Reason        string             `json:"reason"`
	Error         string             `json:"error"`
}

func parseClassifyDetails(raw json.RawMessage) classifyDetails {
	var d classifyDetails
	_ = json.Unmarshal(raw, &d)
	return d
}

type genericErrorDetail struct {
	Error string `json:"error"`
}

func parseGenericError(raw json.RawMessage) string {
	var d genericErrorDetail
	if err := json.Unmarshal(raw, &d); err == nil {
		return d.Error
	}
	return ""
}

type keyValuePair struct {
	Key   string
	Value string
}

func parseGenericKeyValues(raw json.RawMessage) []keyValuePair {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	pairs := make([]keyValuePair, 0, len(keys))
	for _, k := range keys {
		v := m[k]
		var str string
		switch val := v.(type) {
		case nil:
			str = "—"
		case string:
			str = val
		case bool:
			if val {
				str = "Yes"
			} else {
				str = "No"
			}
		case float64:
			if val == math.Trunc(val) {
				str = fmt.Sprintf("%.0f", val)
			} else {
				str = fmt.Sprintf("%.2f", val)
			}
		default:
			b, err := json.Marshal(val)
			if err == nil {
				str = string(b)
			} else {
				str = fmt.Sprintf("%v", val)
			}
		}
		pairs = append(pairs, keyValuePair{
			Key:   titleCaseWords(strings.ReplaceAll(k, "_", " ")),
			Value: str,
		})
	}
	return pairs
}
