package session

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/charmbracelet/crush/internal/db"
)

// PinEnvironment returns systemPrompt with the date and git status the session
// first ran with.
//
// Both sit ahead of the conversation, and a provider reuses what it has cached
// only up to the first difference. Crush reads them again each time it starts,
// so resuming a session after a single edit made the provider read the whole
// conversation anew: minutes, on a local model holding a few hundred thousand
// tokens. The prompt already calls the git status a snapshot from the start of
// the conversation; this makes it one.
//
// They are taken afresh once the session is summarized, as nothing cached
// survives that anyway.
func (s *service) PinEnvironment(ctx context.Context, sess Session, systemPrompt string) (string, error) {
	start, end, ok := findEnvironment(systemPrompt)
	if !ok {
		return systemPrompt, nil
	}
	pinned, err := s.q.GetSessionEnvironment(ctx, sess.ID)
	if err == nil && pinned.SummaryMessageID == sess.SummaryMessageID {
		return systemPrompt[:start] + pinned.Environment + systemPrompt[end:], nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return systemPrompt, err
	}

	environment := systemPrompt[start:end]
	if err != nil && sess.ForkedFrom != "" {
		// A fork begins with a copy of its source's conversation, so it can
		// use the source's cache too.
		source, err := s.q.GetSessionEnvironment(ctx, sess.ForkedFrom)
		if err == nil {
			environment = source.Environment
		} else if !errors.Is(err, sql.ErrNoRows) {
			return systemPrompt, err
		}
	}
	if err := s.q.SetSessionEnvironment(ctx, db.SetSessionEnvironmentParams{
		SessionID:        sess.ID,
		Environment:      environment,
		SummaryMessageID: sess.SummaryMessageID,
	}); err != nil {
		return systemPrompt, err
	}
	return systemPrompt[:start] + environment + systemPrompt[end:], nil
}

// findEnvironment locates the part of a system prompt's <env> block that
// changes between runs: everything from the date to the end of the block.
func findEnvironment(systemPrompt string) (start, end int, ok bool) {
	const open, date, closing = "\n<env>\n", "\nToday's date: ", "\n</env>"
	block := strings.Index(systemPrompt, open)
	if block < 0 {
		return 0, 0, false
	}
	size := strings.Index(systemPrompt[block:], closing)
	if size < 0 {
		return 0, 0, false
	}
	end = block + size
	offset := strings.Index(systemPrompt[block:end], date)
	if offset < 0 {
		return 0, 0, false
	}
	return block + offset, end, true
}
