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

func TestBuildMessageWithInlineImagesAndAttachments(t *testing.T) {
	mta := NewMTA("mail.example.com", "", nil, false)
	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00}
	attBytes := []byte("hello attachment")

	raw, _, _, err := mta.BuildMessage(Message{
		From:     "alice@example.com",
		To:       []string{"bob@example.com"},
		Subject:  "Embedded Image",
		TextBody: "Look:\n![pic](cid:img-1)",
		HTMLBody: `<p>Look:</p><img src="cid:abc@example.com" alt="pic">`,
		InlineImages: []InlineImage{
			{
				ContentID:   "abc@example.com",
				Filename:    "pic.png",
				ContentType: "image/png",
				Content:     bytes.NewReader(pngBytes),
			},
		},
		Attachments: []Attachment{
			{
				Filename:    "notes.txt",
				ContentType: "text/plain",
				Content:     bytes.NewReader(attBytes),
			},
		},
	})
	require.NoError(t, err)
	assert.Contains(t, string(raw), "multipart/related")

	mr, err := gomail.CreateReader(bytes.NewReader(raw))
	require.NoError(t, err)

	var gotPlain, gotHTML string
	var gotInlineBytes []byte
	var gotInlineCID string
	var gotAttBytes []byte
	var gotAttName string

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		body, err := io.ReadAll(part.Body)
		require.NoError(t, err)

		switch h := part.Header.(type) {
		case *gomail.InlineHeader:
			ct, _, _ := h.ContentType()
			switch {
			case strings.HasPrefix(ct, "text/plain"):
				gotPlain = string(body)
			case strings.HasPrefix(ct, "text/html"):
				gotHTML = string(body)
			case strings.HasPrefix(ct, "image/png"):
				gotInlineBytes = body
				gotInlineCID = h.Get("Content-ID")
			}
		case *gomail.AttachmentHeader:
			gotAttName, _ = h.Filename()
			gotAttBytes = body
		}
	}

	assert.Equal(t, "Look:\n![pic](cid:img-1)", strings.ReplaceAll(gotPlain, "\r\n", "\n"))
	assert.Contains(t, gotHTML, `cid:abc@example.com`)
	assert.Equal(t, "<abc@example.com>", gotInlineCID)
	assert.Equal(t, pngBytes, gotInlineBytes)
	assert.Equal(t, "notes.txt", gotAttName)
	assert.Equal(t, attBytes, gotAttBytes)
}
