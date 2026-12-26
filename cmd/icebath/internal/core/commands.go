package core

import (
	"context"

	"github.com/lotekrelay/icebath/v2"
	referencesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/references/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/references/v1/referencesv1connect"
	slashv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/slash/v1/slashv1connect"
)

// readCommands reads the slash commands the server offers this window in its folder.
func (a *App) readCommands() {
	conn, err := a.Conn()
	if err != nil {
		return
	}
	epoch := a.Link.Get().Epoch
	answer, err := slashv1connect.NewSlashServiceClient(conn).List(a.ctx, &slashv1.ListRequest{Surface: icebath.KindTUI, Folder: a.Folder})
	if err != nil || a.Link.Get().Epoch != epoch {
		return
	}
	a.Commands.Set(answer.GetCommands())
}

// Complete returns ranked completions for a typed slash command line, and where in the line each one starts.
func (a *App) Complete(ctx context.Context, line string) (*slashv1.CompleteResponse, error) {
	conn, err := a.Conn()
	if err != nil {
		return nil, err
	}
	return slashv1connect.NewSlashServiceClient(conn).Complete(ctx, &slashv1.CompleteRequest{Line: line, Session: a.Shown.Get().ID,
		Folder: a.Folder, Surface: icebath.KindTUI})
}

// Refer returns completions for the reference the user types, from its "@" to the cursor.
func (a *App) Refer(ctx context.Context, word string) (*referencesv1.CompleteResponse, error) {
	conn, err := a.Conn()
	if err != nil {
		return nil, err
	}
	return referencesv1connect.NewReferencesServiceClient(conn).Complete(ctx, &referencesv1.CompleteRequest{Word: word,
		SessionId: a.Shown.Get().ID, Directory: a.Folder})
}

// Reference returns the reference text that attaches path to a message.
func (a *App) Reference(ctx context.Context, path string, folder bool) (string, error) {
	conn, err := a.Conn()
	if err != nil {
		return "", err
	}
	answer, err := referencesv1connect.NewReferencesServiceClient(conn).Reference(ctx, &referencesv1.ReferenceRequest{Path: path, Folder: folder})
	return answer.GetText(), err
}
