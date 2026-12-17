package mcpserver

import (
	"time"

	"github.com/calebtonn/coal/internal/capture"
	"github.com/calebtonn/coal/internal/fold"
	"github.com/calebtonn/coal/internal/queue"
)

// drainWait is how long a drain waits for the queue lock. Claude Code's
// SessionEnd hook only queues its event, so another tool reading through
// this server right after Claude Code exits would miss the end-of-session
// state unless the server folds it first.
const drainWait = time.Second

// drain folds pending hook events before a read. It never fails the
// request: a locked queue, an empty queue or an error is logged and the
// read goes on with what is already folded.
func (s *server) drain(where string) {
	_, busy, err := queue.DrainUntil(s.app.Store.Dir(), func(e *capture.Event) error { return fold.Apply(s.app, e) }, time.Now().Add(drainWait))
	if err != nil {
		s.log.Warn("queue drain", "at", where, "err", err)
	} else if busy {
		s.log.Info("queue busy; reading the last folded state", "at", where, "wait", drainWait.String())
	}
}
