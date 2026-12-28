package secrets

import (
	"context"
	"slices"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// setUp returns the action that opens a store's setup.
func (d desk) setUp(s *secretsv1.Source) kit.Action {
	return kit.Action{Label: kit.T("Set up"), Key: "s", Primary: !s.GetEnabled(), Do: func() {
		d.push(kit.T("Set up %s", s.GetLabel()), setupPage(setupProps{desk: d, store: s, leave: func() { d.env.Back() }}))
	}}
}

// turn returns the action that turns a store on or off.
func (d desk) turn(s *secretsv1.Source) kit.Action {
	on := !s.GetEnabled()
	act := kit.Action{Label: kit.T("Turn off"), Key: "t", Tone: style.Warning,
		Confirm: kit.T("Turn off %s? icebath stops setting its variables but keeps its settings and token.", s.GetLabel())}
	if on {
		act = kit.Action{Label: kit.T("Turn on"), Key: "t",
			Confirm: kit.T("Turn on %s? Its secrets load into this profile now and whenever icebath starts.", s.GetLabel())}
	}
	act.Run = func(ctx context.Context) error {
		answer, err := d.stores().Switch(ctx, &secretsv1.SwitchRequest{Profile: d.profile, Name: s.GetName(), On: on})
		if err == nil {
			d.done(s.GetLabel(), answer.GetNote())
		}
		return err
	}
	return act
}

// preview returns the action that shows what loading a store does.
func (d desk) preview(s *secretsv1.Source) kit.Action {
	return kit.Action{Label: kit.T("Preview"), Key: "p", Do: func() {
		d.push(kit.T("Preview of %s", s.GetLabel()), previewPage(previewProps{desk: d, store: s, leave: func() { d.env.Back() }}))
	}}
}

// reordered returns the store names with one store moved by a number of places, or nil when it cannot move there. Mapped stores are
// always asked before the others, so a store only changes places with a store that has the same shape.
func reordered(all []*secretsv1.Source, name string, by int) []string {
	at := slices.IndexFunc(all, func(s *secretsv1.Source) bool { return s.GetName() == name })
	to := at + by
	if at < 0 || to < 0 || to >= len(all) || all[to].GetShape() != all[at].GetShape() {
		return nil
	}
	names := make([]string, len(all))
	for i, s := range all {
		names[i] = s.GetName()
	}
	names[at], names[to] = names[to], names[at]
	return names
}

// move returns the action that moves a store up or down in the order. It is hidden when the store cannot move.
func (d desk) move(all []*secretsv1.Source, s *secretsv1.Source, by int) kit.Action {
	names := reordered(all, s.GetName(), by)
	act := kit.Action{Label: kit.T("Move up"), Key: "u", Hidden: names == nil}
	if by > 0 {
		act.Label, act.Key = kit.T("Move down"), "n"
	}
	act.Run = func(ctx context.Context) error {
		answer, err := d.stores().Reorder(ctx, &secretsv1.ReorderRequest{Profile: d.profile, Names: names})
		if err == nil {
			d.done(kit.T("Store order"), answer.GetNote())
		}
		return err
	}
	return act
}

// check returns the action that checks whether a store's sign-in works.
func (d desk) check(s *secretsv1.Source) kit.Action {
	return kit.Action{Label: kit.T("Check the sign-in"), Key: "c", Do: func() {
		d.env.Task(kit.Task{Title: kit.T("Check the %s sign-in", s.GetLabel()), Run: func(ctx context.Context, log *kit.Log) error {
			log.Progress(kit.T("Signing in to %s", s.GetLabel()), 0, 0)
			answer, err := d.stores().Check(ctx, &secretsv1.CheckRequest{Profile: d.profile, Name: s.GetName()})
			if err != nil {
				return err
			}
			for _, w := range answer.GetWarnings() {
				log.Say(style.Warning, w)
			}
			if answer.GetRefusal() != nil {
				return refused(answer.GetRefusal())
			}
			switch {
			case answer.GetSkipped() != "":
				log.Say(style.Warning, kit.T("The check did not run. %s", answer.GetSkipped()))
			case answer.GetPassed():
				log.Say(style.Success, kit.T("%s accepts the sign-in.", s.GetLabel()))
			}
			if answer.GetIdentity() != "" {
				log.Line(kit.T("Signed in as %s", answer.GetIdentity()))
			}
			for _, said := range []string{answer.GetNote(), answer.GetRemedy()} {
				if said != "" {
					log.Line(said)
				}
			}
			return nil
		}})
	}}
}

// saveToken returns the action that asks for a store's new token and saves it.
func (d desk) saveToken(s *secretsv1.Source) kit.Action {
	title := kit.T("Save the %s token", s.GetLabel())
	return kit.Action{Label: kit.T("Save a token"), Key: "w", Hidden: s.GetTokenEnv() == "", Do: func() {
		d.env.Ask(title, kit.FormProps{
			Message: &secretsv1.SaveTokenRequest{Profile: d.profile, Name: s.GetName(), Verify: true},
			Only:    []string{"token", "verify"}, Secret: []string{"token"}, Yes: kit.T("Save"),
			Labels: map[string]string{"token": kit.T("Token"), "verify": kit.T("Check it before saving")},
			Hints: map[string]string{
				"token":  joined(s.GetTokenHelp(), kit.T("It is saved in the profile's keys file and never shown again.")),
				"verify": kit.T("The token is only saved if the store accepts it. This can install the program the store uses to sign in."),
			},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				request := m.(*secretsv1.SaveTokenRequest)
				request.RequestId = uuid.NewString()
				answer, err := d.stores().SaveToken(ctx, request)
				if err != nil {
					return err
				}
				if !answer.GetSaved() {
					if err := refused(answer.GetRefusal()); err != nil {
						return err
					}
				}
				d.changed()
				d.env.Show(title, column(
					kit.Banner(style.Success, kit.T("The token is saved.")),
					banners(style.Warning, answer.GetWarnings()...),
					kit.Facts(
						kit.Fact{Label: kit.T("Signed in as"), Value: answer.GetIdentity()},
						kit.Fact{Label: kit.T("Access"), Value: answer.GetNote()},
						kit.Fact{Label: kit.T("Variable"), Value: answer.GetTokenEnv()},
						kit.Fact{Label: kit.T("Keys file"), Value: answer.GetEnvPath()},
						kit.Fact{Label: kit.T("Next step"), Value: answer.GetRemedy()},
					),
				))
				return nil
			},
		})
	}}
}

// forget returns the action that removes a store's token.
func (d desk) forget(s *secretsv1.Source) kit.Action {
	return kit.Action{Label: kit.T("Forget the token"), Key: "f", Tone: style.Danger, Hidden: !s.GetTokenSet(),
		Confirm: kit.T("Remove the %s token from the keys file? The store can no longer sign in with it, and icebath does not keep a copy.",
			s.GetLabel()),
		Run: func(ctx context.Context) error {
			answer, err := d.stores().Forget(ctx, &secretsv1.ForgetRequest{Profile: d.profile, Name: s.GetName(), RequestId: uuid.NewString()})
			if err == nil {
				d.done(s.GetLabel(), answer.GetNote())
			}
			return err
		}}
}

// bind returns the action that maps another variable to a store's item.
func (d desk) bind(s *secretsv1.Source) kit.Action {
	return kit.Action{Label: kit.T("Add a variable"), Key: "a", Hidden: s.GetShape() != mapped, Do: func() {
		d.env.Ask(kit.T("Fill a variable from %s", s.GetLabel()), kit.FormProps{
			Message: &secretsv1.BindRequest{Profile: d.profile, Name: s.GetName(), Add: true},
			Only:    []string{"variable", "reference"}, Yes: kit.T("Add"),
			Labels: map[string]string{"variable": kit.T("Variable"), "reference": kit.T("Reference")},
			Hints: map[string]string{
				"variable":  kit.T("The name of the variable, such as OPENAI_API_KEY."),
				"reference": referenceHint(s),
			},
			OnSubmit: func(ctx context.Context, m proto.Message) error {
				return d.bound(ctx, s, m.(*secretsv1.BindRequest))
			},
		})
	}}
}

// referenceHint says what a store's references look like and where to find them.
func referenceHint(s *secretsv1.Source) string {
	example := ""
	if s.GetExample() != "" {
		example = kit.T("The value's location in the store, such as %s.", s.GetExample())
	}
	return joined(example, s.GetFind())
}

// bound sends a mapping to the server and shows the server's note in a toast.
func (d desk) bound(ctx context.Context, s *secretsv1.Source, request *secretsv1.BindRequest) error {
	request.RequestId = uuid.NewString()
	answer, err := d.stores().Bind(ctx, request)
	if err == nil {
		d.done(s.GetLabel(), answer.GetNote())
	}
	return err
}

// bindingActions returns the actions for a variable that a store fills.
func (d desk) bindingActions(s *secretsv1.Source, b *secretsv1.Binding) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Change the reference"), Key: "e", Do: func() {
			d.env.Prompt(kit.Prompt{
				Title: kit.T("Fill %s from", b.GetVariable()), Label: kit.T("Reference"), Value: b.GetReference(), Hint: referenceHint(s),
				Yes: kit.T("Save"),
				Submit: func(ctx context.Context, reference string) error {
					return d.bound(ctx, s, &secretsv1.BindRequest{Profile: d.profile, Name: s.GetName(), Variable: b.GetVariable(), Reference: reference})
				},
			})
		}},
		{Label: kit.T("Rename"), Key: "m", Do: func() {
			d.env.Prompt(kit.Prompt{
				Title: kit.T("Rename %s", b.GetVariable()), Label: kit.T("New name"), Value: b.GetVariable(), Yes: kit.T("Rename"),
				Hint: kit.T("The store will fill the variable under this name. The reference stays the same."),
				Submit: func(ctx context.Context, to string) error {
					answer, err := d.stores().Rename(ctx, &secretsv1.RenameRequest{
						Profile: d.profile, Name: s.GetName(), Variable: b.GetVariable(), To: to, RequestId: uuid.NewString(),
					})
					if err == nil {
						d.done(s.GetLabel(), answer.GetNote())
					}
					return err
				},
			})
		}},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Stop filling %s from %s? The item stays in the store.", b.GetVariable(), s.GetLabel()),
			Run: func(ctx context.Context) error {
				answer, err := d.stores().Unbind(ctx, &secretsv1.UnbindRequest{
					Profile: d.profile, Name: s.GetName(), Variable: b.GetVariable(), RequestId: uuid.NewString(),
				})
				if err == nil {
					d.done(s.GetLabel(), answer.GetNote())
				}
				return err
			}},
	}
}
