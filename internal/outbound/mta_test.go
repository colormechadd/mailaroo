package outbound

import (
	"bytes"
	"io"
	"strings"
	"testing"

	gomail "github.com/emersion/go-message/mail"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildMessageMultipartAlternative(t *testing.T) {
	mta := NewMTA("mail.example.com", "", nil, false)
	raw, from, recipients, err := mta.BuildMessage(Message{
		From:     "alice@example.com",
		To:       []string{"bob@example.com"},
		Subject:  "Markdown Test",
		TextBody: "# Hello\n\n**World**",
		HTMLBody: "<div><h1>Hello</h1><p><strong>World</strong></p></div>",
	})
	require.NoError(t, err)
	assert.Equal(t, "alice@example.com", from)
	assert.Equal(t, []string{"bob@example.com"}, recipients)

	mr, err := gomail.CreateReader(bytes.NewReader(raw))
	require.NoError(t, err)

	var gotPlain, gotHTML string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		ih, ok := part.Header.(*gomail.InlineHeader)
		require.True(t, ok)
		ct, _, err := ih.ContentType()
		require.NoError(t, err)
		body, err := io.ReadAll(part.Body)
		require.NoError(t, err)
		switch {
		case strings.HasPrefix(ct, "text/plain"):
			gotPlain = string(body)
		case strings.HasPrefix(ct, "text/html"):
			gotHTML = string(body)
		}
	}

	assert.Equal(t, "# Hello\n\n**World**", strings.ReplaceAll(gotPlain, "\r\n", "\n"))
	assert.Equal(t, "<div><h1>Hello</h1><p><strong>World</strong></p></div>", strings.TrimSpace(gotHTML))
}
