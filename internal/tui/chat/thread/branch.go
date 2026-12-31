package thread

import (
	"context"
	"crypto/rand"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

// Branch makes a conversation of its own from s: from all of it, or with before from what came before that message. An ID on the request keeps
// one that goes again after a lost answer from making a second branch. The server refuses the ID, and does nothing then, while a reply runs, for
// a conversation another window holds or that was imported, and where a summary moved the conversation on from the session it began in. It takes
// the same request without one.
func Branch(ctx context.Context, w *icebath.Client, s *sessionsv1.Session, before int64) (*sessionsv1.Session, error) {
	request := &sessionsv1.BranchRequest{Id: s.GetId(), Profile: s.GetProfile(), Before: before, RequestId: rand.Text()}
	made, err := w.BranchSession(ctx, s, request)
	if _, refused := icebath.RefusalOf(err); refused {
		request.RequestId = ""
		made, err = w.BranchSession(ctx, s, request)
	}
	return made.GetSession(), err
}
