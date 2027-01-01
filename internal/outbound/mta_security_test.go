package outbound

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/colormechadd/mailaroo/pkg/models"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubQueueDB struct {
	mu       sync.Mutex
	jobs     []models.OutboundJob
	deferred []uuid.UUID
}

func (s *stubQueueDB) ClaimOutboundJobs(_ context.Context, _ int) ([]models.OutboundJob, error) {
	return s.jobs, nil
}
func (s *stubQueueDB) UpdateOutboundJobDelivered(_ context.Context, _ uuid.UUID) error { return nil }
func (s *stubQueueDB) UpdateOutboundJobFailed(_ context.Context, _ uuid.UUID, _ string) error {
	return nil
}
func (s *stubQueueDB) UpdateOutboundJobDeferred(_ context.Context, id uuid.UUID, _ string, _ int, _ time.Time) error {
	s.mu.Lock()
	s.deferred = append(s.deferred, id)
	s.mu.Unlock()
	return nil
}
func (s *stubQueueDB) InsertOutboundJobAttempt(_ context.Context, _ uuid.UUID, _ int, _ string, _ *string) error {
	return nil
}

func TestQueueProcessRedefersUnstartedJobsOnShutdown(t *testing.T) {
	jobs := make([]models.OutboundJob, maxConcurrentDeliveries+2)
	for i := range jobs {
		jobs[i] = models.OutboundJob{
			ID:          uuid.Must(uuid.NewV7()),
			FromAddress: "alice@example.com",
			Recipients:  []string{"bob@example.invalid"},
			RawMessage:  []byte("Subject: test\r\n\r\nhi"),
			MaxAttempts: 5,
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	mta := NewMTA("mail.example.com", "", nil, false)
	var startedCount int
	var mu sync.Mutex
	mta.lookupMX = func(callCtx context.Context, _ string) ([]*net.MX, error) {
		mu.Lock()
		startedCount++
		if startedCount == maxConcurrentDeliveries {
			cancel()
		}
		mu.Unlock()
		<-callCtx.Done()
		return nil, callCtx.Err()
	}

	qdb := &stubQueueDB{jobs: jobs}
	q := NewQueue(qdb, mta)
	q.process(ctx)

	qdb.mu.Lock()
	defer qdb.mu.Unlock()
	// Every claimed job (both cancelled in-flight and unstarted) must be re-deferred, never stranded in SENDING.
	assert.Len(t, qdb.deferred, len(jobs))
}

func TestDeliverToDomainBlocksPrivateMXSSRF(t *testing.T) {
	mta := NewMTA("mail.example.com", "", nil, false)
	mta.lookupMX = func(_ context.Context, _ string) ([]*net.MX, error) {
		return []*net.MX{{Host: "127.0.0.1", Pref: 10}}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := mta.SendWithResponseContext(ctx, "alice@example.com", []string{"bob@ssrf.test"}, []byte("Subject: test\r\n\r\nhi"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not allowed")
}

func TestDeliverToDomainEnforcesDeadlineOnStallingMX(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()

	// Accept connection and stall forever without writing an SMTP banner
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		time.Sleep(5 * time.Second)
	}()

	mta := NewMTA("mail.example.com", "", nil, false)
	mta.lookupMX = func(_ context.Context, _ string) ([]*net.MX, error) {
		return []*net.MX{{Host: "stalling.mx.test", Pref: 10}}, nil
	}
	mta.dialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
	}

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	_, err = mta.SendWithResponseContext(ctx, "alice@example.com", []string{"bob@stalling.test"}, []byte("Subject: test\r\n\r\nhi"))
	require.Error(t, err)
	assert.Less(t, time.Since(start), 2*time.Second, "delivery should honor deadline instead of hanging")
}
