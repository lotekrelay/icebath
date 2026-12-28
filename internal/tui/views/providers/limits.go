package providers

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type limitsProps struct {
	desk
	listed []*providerv1.Provider // Providers to show limits for
	one    bool                   // The table is on a single provider's page
}

// limits shows the abilities and limits that the user has set for providers and models in a table. They override the values that icebath
// detects automatically.
var limits = component.New(func(c *state.Ctx, props limitsProps) element.Node {
	d := props.desk
	all := read(c, d, func(ctx context.Context) (*providerv1.LimitsResponse, error) {
		return d.api().Limits(ctx, &providerv1.LimitsRequest{Profile: d.profile})
	})
	return kit.Load(all, func(r *providerv1.LimitsResponse) element.Node {
		var rows []*providerv1.Limit
		for _, l := range r.GetLimits() {
			if named(props.listed, l.GetProvider()) != nil {
				rows = append(rows, l)
			}
		}
		columns := []kit.Column[*providerv1.Limit]{
			{Title: kit.T("Model"), Width: style.Fr(2), Text: func(l *providerv1.Limit) string { return kit.Or(l.GetModel(), kit.T("All models")) }},
			{Title: kit.T("Settings"), Width: style.Fr(4), Text: func(l *providerv1.Limit) string { return limitText(l, r.GetFields()) }},
		}
		if !props.one {
			columns = append([]kit.Column[*providerv1.Limit]{{Title: kit.T("Provider"), Width: style.Fr(1), Text: (*providerv1.Limit).GetProviderTitle}},
				columns...)
		}
		return kit.Body(kit.BodyProps{Plain: true, About: kit.T("Model limits and abilities that you set yourself. icebath detects everything else automatically."),
			Actions: []kit.Action{
				{Label: kit.T("Set for all models"), Key: "a", Hidden: !props.one, Do: func() { d.editLimit(r, props.listed[0], "") }},
				{Label: kit.T("Set for one model"), Key: "m", Hidden: !props.one, Do: func() { d.pickLimit(r, props.listed[0]) }},
				{Label: kit.T("Set limits"), Key: "a", Hidden: props.one || len(props.listed) == 0, Do: func() { d.pickLimited(r, props.listed) }},
			}},
			kit.Table(kit.TableProps[*providerv1.Limit]{
				Label: kit.T("Limits"), Items: rows, Columns: columns, Empty: kit.T("No limits are set. icebath detects what each model can do."),
				Key:    func(l *providerv1.Limit) string { return l.GetProvider() + "\x00" + l.GetModel() },
				OnOpen: func(l *providerv1.Limit) { d.editLimit(r, named(props.listed, l.GetProvider()), l.GetModel()) },
				Actions: func(l *providerv1.Limit) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Edit"), Key: "e", Do: func() { d.editLimit(r, named(props.listed, l.GetProvider()), l.GetModel()) }},
						{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
							Confirm: kit.T("Remove the limits for %s from %s? icebath then detects them automatically.",
								kit.Or(l.GetModel(), kit.T("all models")), l.GetProviderTitle()),
							Run: func(ctx context.Context) error {
								_, err := d.api().RemoveLimit(ctx, &providerv1.RemoveLimitRequest{Provider: l.GetProvider(), Model: l.GetModel(), Profile: d.profile})
								if err == nil {
									d.done(l.GetProviderTitle(), kit.T("The limits are removed."))
								}
								return err
							}},
					}
				},
			}))
	})
})

// pickLimited asks for a provider, and then whether to set limits for all its models or for a single model.
func (d desk) pickLimited(r *providerv1.LimitsResponse, listed []*providerv1.Provider) {
	options := make([]kit.Choice, len(listed))
	for i, p := range listed {
		options[i] = kit.Choice{Value: p.GetName(), Label: p.GetDisplayName(), About: p.GetState()}
	}
	d.env.Choose(kit.Choosing{Title: kit.T("Set limits for a provider"), Options: options, Pick: func(_ context.Context, name string) error {
		p := named(listed, name)
		d.env.Choose(kit.Choosing{Title: kit.T("Limits for %s", p.GetDisplayName()), Options: []kit.Choice{
			{Value: "every", Label: kit.T("For all models")}, {Value: "one", Label: kit.T("For one model")},
		}, Pick: func(_ context.Context, which string) error {
			if which == "one" {
				d.pickLimit(r, p)
				return nil
			}
			d.editLimit(r, p, "")
			return nil
		}})
		return nil
	}})
}

// pickLimit asks for a model and then edits its limits.
func (d desk) pickLimit(r *providerv1.LimitsResponse, p *providerv1.Provider) {
	d.pickModel(kit.T("Set limits for a model"), p.GetName(), nil, func(_ context.Context, model string) error {
		d.editLimit(r, p, model)
		return nil
	})
}

// limitOf loads the limits and then edits a model's limits. It is for pages that have not loaded them.
func (d desk) limitOf(ctx context.Context, p *providerv1.Provider, model string) error {
	r, err := d.api().Limits(ctx, &providerv1.LimitsRequest{Profile: d.profile})
	if err == nil {
		d.editLimit(r, p, model)
	}
	return err
}

// Values for a limit's toggle. An empty value means that icebath detects the setting automatically.
const (
	switchOn  = "true"
	switchOff = "false"
)

// editLimit edits the limits for a provider, or for one of its models. The server defines the fields.
func (d desk) editLimit(r *providerv1.LimitsResponse, p *providerv1.Provider, model string) {
	before := &providerv1.Limit{Provider: p.GetName(), Model: model}
	for _, l := range r.GetLimits() {
		if l.GetProvider() == p.GetName() && l.GetModel() == model {
			before = l
		}
	}
	automatic := kit.Choice{Value: "", Label: kit.T("Automatic")}
	var fields []field
	for _, f := range r.GetFields() {
		one := field{ID: f.GetName(), Label: f.GetTitle(), Hint: f.GetAbout(), Value: limitValue(before, f)}
		switch f.GetKind() {
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOGGLE:
			one.Choices = []kit.Choice{automatic, {Value: switchOn, Label: kit.T("On")}, {Value: switchOff, Label: kit.T("Off")}}
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TEXT:
			if len(f.GetChoices()) > 0 {
				one.Choices = []kit.Choice{automatic}
				for _, value := range f.GetChoices() {
					one.Choices = append(one.Choices, kit.Choice{Value: value})
				}
			}
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOKENS:
			one.Place = kit.T("Automatic")
		case providerv1.LimitFieldKind_LIMIT_FIELD_KIND_LIST:
			one.Lines, one.Place = true, kit.T("One per line")
		}
		fields = append(fields, one)
	}
	title := kit.T("Limits for %s", p.GetDisplayName())
	if model != "" {
		title = kit.T("Limits for %s", model)
	}
	d.ask(sheet{Title: title, Yes: kit.T("Save"), Fields: fields, About: kit.T("icebath detects every value that you leave at Automatic."),
		Submit: func(ctx context.Context, values map[string]string) error {
			after := proto.Clone(before).(*providerv1.Limit)
			for _, f := range r.GetFields() {
				if err := setLimitValue(after, f, values[f.GetName()]); err != nil {
					return err
				}
			}
			_, err := d.api().SetLimit(ctx, &providerv1.SetLimitRequest{Limit: after, Profile: d.profile})
			if err == nil {
				d.done(kit.Or(model, p.GetDisplayName()), kit.T("The limits are saved."))
			}
			return err
		}})
}

// limitField returns the message field that f describes, or nil if this program does not recognize it.
func limitField(l *providerv1.Limit, f *providerv1.LimitField) protoreflect.FieldDescriptor {
	return l.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(f.GetName()))
}

// limitValue returns a limit field's value as editable text. It is empty if the field is not set.
func limitValue(l *providerv1.Limit, f *providerv1.LimitField) string {
	fd := limitField(l, f)
	if fd == nil || !l.ProtoReflect().Has(fd) {
		return ""
	}
	v := l.ProtoReflect().Get(fd)
	switch {
	case fd.IsList():
		names := make([]string, v.List().Len())
		for i := range names {
			names[i] = v.List().Get(i).String()
		}
		return strings.Join(names, "\n")
	case fd.Kind() == protoreflect.BoolKind:
		return strconv.FormatBool(v.Bool())
	case fd.Kind() == protoreflect.Int64Kind:
		return strconv.FormatInt(v.Int(), 10)
	}
	return v.String()
}

// setLimitValue stores the user's text or choice in a limit field. Empty text clears the field.
func setLimitValue(l *providerv1.Limit, f *providerv1.LimitField, typed string) error {
	fd, m := limitField(l, f), l.ProtoReflect()
	if fd == nil {
		return nil
	}
	typed = strings.TrimSpace(typed)
	m.Clear(fd)
	switch {
	case typed == "":
	case fd.IsList():
		list := m.Mutable(fd).List()
		for _, name := range linesOf(typed) {
			list.Append(protoreflect.ValueOfString(name))
		}
	case fd.Kind() == protoreflect.BoolKind:
		m.Set(fd, protoreflect.ValueOfBool(typed == switchOn))
	case fd.Kind() == protoreflect.Int64Kind:
		n, err := strconv.ParseInt(strings.NewReplacer(",", "", " ", "", "_", "").Replace(typed), 10, 64)
		if err != nil {
			return errors.New(kit.T("%s: enter a whole number.", f.GetTitle()))
		}
		m.Set(fd, protoreflect.ValueOfInt64(n))
	default:
		m.Set(fd, protoreflect.ValueOfString(typed))
	}
	return nil
}

// limitText describes a limit's settings with the server's field titles.
func limitText(l *providerv1.Limit, fields []*providerv1.LimitField) string {
	var said []string
	for _, f := range fields {
		value := limitValue(l, f)
		switch {
		case value == "":
			continue
		case f.GetKind() == providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOGGLE && value == switchOn:
			value = kit.T("on")
		case f.GetKind() == providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOGGLE:
			value = kit.T("off")
		case f.GetKind() == providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOKENS:
			value = tokens(l.GetContextWindow())
		}
		said = append(said, f.GetTitle()+" "+strings.Join(slices.Collect(strings.SplitSeq(value, "\n")), " "))
	}
	return strings.Join(said, ", ")
}
