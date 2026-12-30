package classifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	defaultJevURL   = "https://api.typesafe.ai/v1"
	defaultJevModel = "jev-latest"
)

type JevConfig struct {
	APIKey string
	Model  string
	URL    string
}

type jevProvider struct {
	config JevConfig
	client *http.Client
}

func NewJev(cfg JevConfig) Classifier {
	url := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if url == "" {
		url = defaultJevURL
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = defaultJevModel
	}
	return &jevProvider{
		config: JevConfig{
			APIKey: cfg.APIKey,
			Model:  model,
			URL:    url,
		},
		client: &http.Client{Timeout: 15 * time.Second},
	}
}

type jevQuestion struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

type jevRequest struct {
	Model     string                 `json:"model"`
	State     string                 `json:"state"`
	Questions map[string]jevQuestion `json:"questions"`
}

type jevAnswer struct {
	Type          string             `json:"type"`
	Choice        string             `json:"choice"`
	Probabilities map[string]float64 `json:"probabilities"`
	Confidence    *float64           `json:"confidence"`
}

type jevResponse struct {
	Model   string               `json:"model"`
	Answers map[string]jevAnswer `json:"answers"`
}

var jevCategoryCriteria = map[string]string{
	string(NeedsResponse): "A message from a person or organization that explicitly asks a question, makes a request, or expects a reply.",
	string(Personal):      "Personal correspondence from friends, family, or acquaintances that does not require a specific action or reply.",
	string(Marketing):     "Promotional offers, sales, discounts, advertisements, or product marketing campaigns.",
	string(Newsletter):    "Subscribed digests, regular editorial updates, blog posts, or curated news publications.",
	string(Transactional): "Receipts, order confirmations, shipping updates, invoices, password resets, or security verification codes.",
	string(Notification):  "Automated alerts, activity updates, calendar reminders, account notices, or system notifications.",
	string(Spam):          "Unsolicited junk mail, phishing attempts, scams, or deceptive bulk messages.",
}

func (j *jevProvider) Classify(ctx context.Context, input ClassifyInput) (Category, error) {
	res, err := j.ClassifyDetailed(ctx, input)
	if err != nil {
		return "", err
	}
	return res.Category, nil
}

func (j *jevProvider) ClassifyDetailed(ctx context.Context, input ClassifyInput) (*ClassificationResult, error) {
	var state strings.Builder
	state.WriteString("From: ")
	state.WriteString(input.From)
	state.WriteString("\nTo: ")
	state.WriteString(input.To)
	state.WriteString("\nSubject: ")
	state.WriteString(input.Subject)
	state.WriteString("\nBody:\n")
	state.WriteString(truncateUTF8(input.Body, 4096))

	body := jevRequest{
		Model: j.config.Model,
		State: state.String(),
		Questions: map[string]jevQuestion{
			"category": {
				Type:         "choice",
				Instructions: "Which category best describes this email?",
				Criteria:     jevCategoryCriteria,
			},
		},
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("classifier: marshal request: %w", err)
	}

	endpoint := j.config.URL
	if !strings.HasSuffix(endpoint, "/systemone") {
		endpoint += "/systemone"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("classifier: create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	if j.config.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+j.config.APIKey)
	}

	resp, err := j.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("classifier: api request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("classifier: read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("classifier: api error (status %d): %s", resp.StatusCode, string(respBody))
	}

	var jevResp jevResponse
	if err := json.Unmarshal(respBody, &jevResp); err != nil {
		return nil, fmt.Errorf("classifier: parse response: %w", err)
	}

	ans, ok := jevResp.Answers["category"]
	if !ok {
		return nil, fmt.Errorf("classifier: no category answer in response")
	}

	category, err := parseCategoryResponse(ans.Choice)
	if err != nil {
		return nil, err
	}

	return &ClassificationResult{
		Category:      category,
		Confidence:    ans.Confidence,
		Probabilities: ans.Probabilities,
	}, nil
}
