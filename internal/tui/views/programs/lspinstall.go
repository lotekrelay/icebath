package programs

import (
	"context"
	"errors"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// follow runs an install and writes its progress to a log. If the connection breaks, it sends the same request again, which waits for
// the first install to finish. It returns the outcome, and an error when a server is still missing.
func (b bench) follow(ctx context.Context, log *kit.Log, request *lspv1.InstallRequest) (*lspv1.Outcome, error) {
	var outcome *lspv1.Outcome
	var refused string
	ended, code := false, int32(0)
	for wait := time.Second; ; wait *= 2 {
		out := &lineWriter{log: log}
		stream, err := b.client().Install(ctx, request)
		if err == nil {
			err = kit.Each(stream, func(e *lspv1.InstallEvent) {
				switch kind := e.GetKind().(type) {
				case *lspv1.InstallEvent_Out:
					out.write(kind.Out)
				case *lspv1.InstallEvent_Err:
					refused = clean(kind.Err)
				case *lspv1.InstallEvent_Outcome:
					outcome = kind.Outcome
				case *lspv1.InstallEvent_ExitCode:
					ended, code = true, kind.ExitCode
				}
			})
		}
		out.close()
		switch {
		case ended:
			sayOutcome(log, outcome)
			if refused != "" {
				return outcome, errors.New(refused)
			}
			if code != 0 {
				return outcome, errors.New(kit.T("A language server could not be installed. The lines above explain what to do."))
			}
			return outcome, nil
		case ctx.Err() != nil:
			log.Say(style.Warning, kit.T("The server will finish this install even though you closed its window. The history will show the result."))
			return outcome, ctx.Err()
		case wait > 16*time.Second || !broken(err):
			if err == nil {
				err = errors.New(kit.T("The connection ended before the install finished. The history shows the result."))
			}
			return outcome, err
		}
		log.Say(style.Warning, kit.T("The connection was lost. Reconnecting to the install."))
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// sayOutcome logs the installed servers and the reasons why others are not installed.
func sayOutcome(log *kit.Log, o *lspv1.Outcome) {
	for _, s := range o.GetInstalled() {
		if s.GetAlready() {
			log.Say(style.Success, kit.T("%s was already installed: %s", s.GetServer(), clean(s.GetPath())))
		} else {
			log.Say(style.Success, kit.T("%s is installed: %s", s.GetServer(), clean(s.GetPath())))
		}
	}
	if len(o.GetInstalled()) == 0 && o.GetDone() != "" {
		log.Say(style.Success, clean(o.GetDone()))
	}
	for _, n := range o.GetNeeds() {
		if n.GetByHand() {
			log.Say(style.Warning, kit.T("%s: you need to install this yourself.", list(n.GetServers())))
		} else {
			log.Say(style.Danger, kit.T("%s: not installed.", list(n.GetServers())))
		}
		log.Line("  " + clean(n.GetText()))
		if n.GetSetting() != "" {
			log.Quiet("  " + kit.T("To avoid this, set %s to %s.", n.GetSetting(), n.GetValue()))
		}
	}
}

// unblock offers to change the settings that prevent servers from being installed, and then to retry the install.
func (b bench) unblock(title string, request *lspv1.InstallRequest, needs []*lspv1.Need) {
	b.env.Dialog(kit.Dialog{Title: kit.T("Install blocked"), Tone: style.Warning, Width: 76, Body: func(shut func()) element.Node {
		var all []element.Node
		for _, n := range needs {
			if n.GetSetting() == "" {
				continue
			}
			all = append(all, component.Col(component.Props{Key: n.GetSetting() + list(n.GetServers()), Gap: 1},
				component.Text(clean(n.GetText())),
				kit.Buttons(kit.Action{
					Label: kit.T("Set %s to %s and try again", n.GetSetting(), n.GetValue()), Primary: true,
					Run: func(ctx context.Context) error {
						_, err := configv1connect.NewConfigServiceClient(b.env.Conn()).Set(ctx, &configv1.SetRequest{
							Key: n.GetSetting(), Value: n.GetValue(), Profile: b.profile,
						})
						if err != nil {
							return err
						}
						shut()
						b.install(title, request)
						return nil
					},
				})))
		}
		all = append(all, kit.Buttons(kit.Action{Label: kit.T("Keep the current settings"), Do: shut}))
		return component.Col(component.Props{Gap: 1}, all...)
	}})
}
