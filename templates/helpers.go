package templates

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"golang.org/x/net/html"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

type MailboxCounts struct {
	Unread int
	Drafts int
}

type DNSCheckResult struct {
	Passed   bool
	Found    string
	Expected string
}

func userInitials(username string) string {
	runes := []rune(strings.TrimSpace(username))
	if len(runes) == 0 {
		return "?"
	}
	if len(runes) == 1 {
		return strings.ToUpper(string(runes))
	}
	return strings.ToUpper(string(runes[:2]))
}

func EncodeCursor(t time.Time, id uuid.UUID) string {
	raw := t.UTC().Format(time.RFC3339Nano) + "|" + id.String()
	return base64.URLEncoding.EncodeToString([]byte(raw))
}

var pEn = message.NewPrinter(language.English)

func formatCount(n int) string {
	return pEn.Sprintf("%d", n)
}

func sortMailboxes(mbs []models.Mailbox) []models.Mailbox {
	sorted := make([]models.Mailbox, len(mbs))
	copy(sorted, mbs)

	priority := map[string]int{
		"inbox": 1,
		"sent":  2,
		"trash": 3,
	}

	sort.Slice(sorted, func(i, j int) bool {
		nameI := strings.ToLower(sorted[i].Name)
		nameJ := strings.ToLower(sorted[j].Name)

		pI, okI := priority[nameI]
		pJ, okJ := priority[nameJ]

		if okI && okJ {
			return pI < pJ
		}
		if okI {
			return true
		}
		if okJ {
			return false
		}
		return nameI < nameJ
	})

	return sorted
}

func getInboxID(mbs []models.Mailbox) uuid.UUID {
	for _, mb := range mbs {
		if strings.ToLower(mb.Name) == "inbox" {
			return mb.ID
		}
	}
	if len(mbs) > 0 {
		return mbs[0].ID
	}
	return uuid.Nil
}

func parseFromAddress(addr string) (name, email string) {
	start := strings.Index(addr, "<")
	end := strings.Index(addr, ">")
	if start >= 0 && end > start {
		name = strings.TrimSpace(addr[:start])
		name = strings.Trim(name, `"'`)
		email = strings.TrimSpace(addr[start+1 : end])
	} else {
		email = strings.TrimSpace(addr)
	}
	return
}

func getInitials(addr string) string {
	if addr == "" {
		return "?"
	}
	start := strings.Index(addr, "<")
	end := strings.Index(addr, ">")
	display := addr
	if start >= 0 && end > start {
		name := strings.TrimSpace(addr[:start])
		name = strings.Trim(name, `"'`)
		if name != "" {
			display = name
		} else {
			display = addr[start+1 : end]
		}
	}
	display = strings.Trim(display, `"'`)
	if display == "" {
		display = addr
	}
	parts := strings.Fields(display)
	if len(parts) > 1 {
		r0 := []rune(parts[0])
		r1 := []rune(parts[1])
		if len(r0) > 0 && len(r1) > 0 {
			return strings.ToUpper(string(r0[0]) + string(r1[0]))
		}
	}
	runes := []rune(display)
	if len(runes) > 0 {
		return strings.ToUpper(string(runes[0]))
	}
	return "?"
}

func getAvatarColor(name string) string {
	colors := []string{"bg-blue-100 text-blue-700", "bg-purple-100 text-purple-700", "bg-pink-100 text-pink-700", "bg-indigo-100 text-indigo-700", "bg-teal-100 text-teal-700", "bg-orange-100 text-orange-700"}
	sum := 0
	for _, r := range name {
		sum += int(r)
	}
	return colors[sum%len(colors)]
}

func lookupContact(contacts map[string]*models.Contact, addr string) *models.Contact {
	if len(contacts) == 0 {
		return nil
	}
	_, email := parseFromAddress(addr)
	return contacts[strings.ToLower(email)]
}

func categoryLabel(cat string) string {
	switch cat {
	case "needs_response":
		return "Needs Reply"
	case "personal":
		return "Personal"
	case "marketing":
		return "Marketing"
	case "newsletter":
		return "Newsletter"
	case "transactional":
		return "Transactional"
	case "notification":
		return "Notification"
	case "spam":
		return "Spam"
	case "none":
		return "None"
	}
	return ""
}

func categoryColor(cat string) string {
	switch cat {
	case "needs_response":
		return "bg-amber-100 text-amber-700"
	case "personal":
		return "bg-blue-100 text-blue-700"
	case "marketing":
		return "bg-orange-100 text-orange-700"
	case "newsletter":
		return "bg-purple-100 text-purple-700"
	case "transactional":
		return "bg-teal-100 text-teal-700"
	case "notification":
		return "bg-gray-100 text-gray-600"
	case "spam":
		return "bg-red-100 text-red-700"
	case "none":
		return "bg-gray-100 text-gray-400"
	}
	return ""
}

func categoryRingColor(cat string) string {
	switch cat {
	case "needs_response":
		return "ring-amber-400"
	case "personal":
		return "ring-blue-400"
	case "marketing":
		return "ring-orange-400"
	case "newsletter":
		return "ring-purple-400"
	case "transactional":
		return "ring-teal-400"
	case "notification":
		return "ring-gray-400"
	case "spam":
		return "ring-red-400"
	case "none":
		return "ring-gray-300"
	}
	return "ring-gray-300"
}

func mailboxFilterTitle(filter string) string {
	switch filter {
	case "starred":
		return "Starred"
	case "archived":
		return "Archived"
	case "sent":
		return "Sent"
	case "drafts":
		return "Drafts"
	case "deleted":
		return "Trash"
	case "quarantined":
		return "Quarantined"
	case "search":
		return "Search"
	default:
		return "Mail"
	}
}

var closingStyleRe = regexp.MustCompile(`(?i)</style`)

func safeCSSForStyleTag(css string) string {
	return closingStyleRe.ReplaceAllString(css, `<\/style`)
}

const iframeTopAnchorID = "mailaroo-email-top"

// rewriteIframeFragmentLinks rewrites in-page fragment links (<a href="#...">)
// for rendering inside an <iframe srcdoc> document that has <base target="_blank">.
//
// In an <iframe srcdoc>, the document URL is "about:srcdoc" while the fallback
// base URL is the parent page's URL (needed so root-relative /proxy/image URLs
// resolve). A bare href="#foo" would therefore resolve against the parent URL
// instead of about:srcdoc, and <base target="_blank"> would open it in a new
// tab. Prefixing with "about:srcdoc" and setting target="_self" triggers native
// same-document fragment scrolling without needing allow-scripts.
func rewriteIframeFragmentLinks(body string) string {
	if !strings.Contains(body, "#") {
		return body
	}
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		return body
	}

	var (
		fragmentLinks []*html.Node
		hasTopTarget  bool
		bodyNode      *html.Node
	)
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if n.Data == "body" && bodyNode == nil {
				bodyNode = n
			}
			for _, a := range n.Attr {
				if a.Key == "id" && strings.EqualFold(strings.TrimSpace(a.Val), "top") {
					hasTopTarget = true
				}
				if n.Data == "a" && a.Key == "name" && strings.EqualFold(strings.TrimSpace(a.Val), "top") {
					hasTopTarget = true
				}
			}
			if n.Data == "a" {
				for _, a := range n.Attr {
					if a.Key == "href" {
						if strings.HasPrefix(strings.TrimSpace(a.Val), "#") {
							fragmentLinks = append(fragmentLinks, n)
						}
						break
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	if len(fragmentLinks) == 0 {
		return body
	}

	needTopAnchor := false
	for _, a := range fragmentLinks {
		var href string
		for _, attr := range a.Attr {
			if attr.Key == "href" {
				href = strings.TrimSpace(attr.Val)
				break
			}
		}
		if href == "#" || (strings.EqualFold(href, "#top") && !hasTopTarget) {
			href = "#" + iframeTopAnchorID
			needTopAnchor = true
		}
		setHTMLAttr(a, "href", "about:srcdoc"+href)
		setHTMLAttr(a, "target", "_self")
		removeHTMLAttr(a, "rel")
	}

	if needTopAnchor && bodyNode != nil {
		topAnchor := &html.Node{
			Type: html.ElementNode,
			Data: "div",
			Attr: []html.Attribute{
				{Key: "id", Val: iframeTopAnchorID},
				{Key: "style", Val: "scroll-margin-top:20px"},
			},
		}
		bodyNode.InsertBefore(topAnchor, bodyNode.FirstChild)
	}

	var buf bytes.Buffer
	if err := html.Render(&buf, doc); err != nil {
		return body
	}
	return buf.String()
}

func setHTMLAttr(n *html.Node, key, val string) {
	for i := range n.Attr {
		if n.Attr[i].Key == key {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: val})
}

func removeHTMLAttr(n *html.Node, key string) {
	dst := n.Attr[:0]
	for _, a := range n.Attr {
		if a.Key != key {
			dst = append(dst, a)
		}
	}
	n.Attr = dst
}

// buildEmailIframeDoc builds an isolated HTML document for rendering inside a
// sandboxed <iframe srcdoc>. Email styles, IDs, and custom CSS stay completely
// isolated from the main Mailaroo UI.
func buildEmailIframeDoc(htmlBody, userCSS, contactCSS string) string {
	htmlBody = rewriteIframeFragmentLinks(htmlBody)

	var head strings.Builder
	head.WriteString(`<meta charset="UTF-8">`)
	head.WriteString(`<base target="_blank">`)
	head.WriteString(`<style>
html, body {
	margin: 0;
	padding: 0;
	background: #ffffff;
	color: #111827;
	font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif;
	font-size: 15px;
	line-height: 1.5;
	overflow-wrap: break-word;
	word-wrap: break-word;
}
body {
	padding: 20px 32px;
}
img {
	max-width: 100%;
	height: auto;
}
a {
	text-decoration: underline;
}
blockquote {
	border-left: 2px solid #d1d5db;
	margin: 0.5em 0;
	padding: 0 0 0 0.75em;
	color: #4b5563;
}
blockquote blockquote {
	margin: 0.25em 0;
}
pre {
	overflow-x: auto;
}
</style>`)
	if strings.TrimSpace(userCSS) != "" {
		head.WriteString("<style>\n")
		head.WriteString(safeCSSForStyleTag(userCSS))
		head.WriteString("\n</style>")
	}
	if strings.TrimSpace(contactCSS) != "" {
		head.WriteString("<style>\n")
		head.WriteString(safeCSSForStyleTag(contactCSS))
		head.WriteString("\n</style>")
	}

	lower := strings.ToLower(htmlBody)
	if idx := strings.Index(lower, "</head>"); idx >= 0 {
		doctype := "<!DOCTYPE html>"
		if strings.HasPrefix(strings.TrimSpace(lower), "<!doctype") {
			doctype = ""
		}
		return doctype + htmlBody[:idx] + head.String() + htmlBody[idx:]
	}
	return "<!DOCTYPE html><html><head>" + head.String() + "</head><body>" + htmlBody + "</body></html>"
}

func getDisplayName(dn *string) string {
	if dn == nil {
		return ""
	}
	return *dn
}

type filterActionOption struct {
	value string
	label string
}

func filterActionOptions() []filterActionOption {
	return []filterActionOption{
		{models.FilterActionArchive, "Archive"},
		{models.FilterActionDelete, "Delete"},
		{models.FilterActionMarkRead, "Mark as Read"},
		{models.FilterActionStar, "Star"},
		{models.FilterActionQuarantine, "Quarantine"},
	}
}

func filterActionBadgeClass(action string) string {
	switch action {
	case models.FilterActionArchive:
		return "bg-blue-100 text-blue-700"
	case models.FilterActionDelete:
		return "bg-red-100 text-red-700"
	case models.FilterActionMarkRead:
		return "bg-green-100 text-green-700"
	case models.FilterActionStar:
		return "bg-yellow-100 text-yellow-700"
	case models.FilterActionQuarantine:
		return "bg-orange-100 text-orange-700"
	default:
		return "bg-gray-100 text-gray-600"
	}
}

func filterConditionsSummary(rule *models.FilterRule) string {
	if len(rule.Conditions) == 0 {
		return "No conditions"
	}
	joiner := " AND "
	if !rule.MatchAll {
		joiner = " OR "
	}
	parts := make([]string, 0, len(rule.Conditions))
	for _, c := range rule.Conditions {
		val := ""
		if c.Value != nil {
			val = " \"" + *c.Value + "\""
		}
		parts = append(parts, c.Field+" "+c.Operator+val)
	}
	result := ""
	for i, p := range parts {
		if i > 0 {
			result += joiner
		}
		result += p
	}
	return result
}

func filterFormData(rule *models.FilterRule) string {
	type condData struct {
		Field    string `json:"field"`
		Operator string `json:"operator"`
		Value    string `json:"value"`
	}
	methods := `, addCondition() { this.conditions.push({ field: 'from', operator: 'contains', value: '' }); }, removeCondition(i) { this.conditions.splice(i, 1); } }`
	if rule == nil {
		return `{ conditions: [{ field: 'from', operator: 'contains', value: '' }]` + methods
	}
	conds := make([]condData, 0, len(rule.Conditions))
	for _, c := range rule.Conditions {
		val := ""
		if c.Value != nil {
			val = *c.Value
		}
		conds = append(conds, condData{Field: c.Field, Operator: c.Operator, Value: val})
	}
	b, err := json.Marshal(conds)
	if err != nil {
		b = []byte("[]")
	}
	return fmt.Sprintf(`{ conditions: %s%s`, b, methods)
}

func stripBackslashes(s string) string {
	s = strings.TrimPrefix(s, "^")
	s = strings.TrimSuffix(s, "$")
	return strings.ReplaceAll(s, `\`, "")
}
