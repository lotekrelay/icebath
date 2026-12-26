package views

import (
	"cmp"
	"context"
	"errors"
	"math"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// providersLimitFields are the fields a limit has, found by the names the server describes them with.
var providersLimitFields = (&providerv1.Limit{}).ProtoReflect().Descriptor().Fields()

// providersLimitOf returns the overrides in limits that the provider named name has for model, or for all its models when model is
// empty, and nil when there are none.
func providersLimitOf(limits *providerv1.LimitsResponse, name, model string) *providerv1.Limit {
	for _, limit := range limits.GetLimits() {
		if limit.GetProvider() == name && limit.GetModel() == model {
			return limit
		}
	}
	return nil
}

// providersLimitWhole reports whether field holds a whole number, and whether it is a small one of 32 bits.
func providersLimitWhole(field protoreflect.FieldDescriptor) (whole, small bool) {
	switch field.Kind() {
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return true, false
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return true, true
	}
	return false, false
}

// providersLimitText returns the value of field in limit, written the way a form shows it, and nothing while the field is left to
// automatic detection.
func providersLimitText(limit *providerv1.Limit, field protoreflect.FieldDescriptor) string {
	if limit == nil || field == nil {
		return ""
	}
	reflected := limit.ProtoReflect()
	if !reflected.IsValid() || !reflected.Has(field) {
		return ""
	}
	value := reflected.Get(field)
	if field.IsList() {
		list := value.List()
		items := make([]string, 0, list.Len())
		for n := range list.Len() {
			items = append(items, list.Get(n).String())
		}
		return strings.Join(items, "\n")
	}
	if whole, _ := providersLimitWhole(field); whole {
		return strconv.FormatInt(value.Int(), 10)
	}
	switch field.Kind() {
	case protoreflect.BoolKind:
		return strconv.FormatBool(value.Bool())
	case protoreflect.StringKind:
		return value.String()
	}
	return ""
}

// providersLimitSet puts the text the user typed into field of reflected, and clears the field when the text is blank, which leaves
// it to automatic detection. It says why text does not fit the field titled title.
func providersLimitSet(w *lang.Language, reflected protoreflect.Message, field protoreflect.FieldDescriptor, title, text string) error {
	text = strings.TrimSpace(text)
	if field.IsList() {
		reflected.Clear(field)
		list := reflected.NewField(field).List()
		for _, name := range strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == ',' }) {
			if name = strings.TrimSpace(name); name != "" {
				list.Append(protoreflect.ValueOfString(name))
			}
		}
		if list.Len() > 0 {
			reflected.Set(field, protoreflect.ValueOfList(list))
		}
		return nil
	}
	if text == "" {
		reflected.Clear(field)
		return nil
	}
	if whole, small := providersLimitWhole(field); whole {
		count, err := strconv.ParseInt(strings.NewReplacer(",", "", "_", "", " ", "").Replace(text), 10, 64)
		switch {
		case err != nil || count < 0 || small && count > math.MaxInt32:
			return errors.New(w.T("%s takes a whole number.", title))
		case count == 0:
			reflected.Clear(field)
		case small:
			reflected.Set(field, protoreflect.ValueOfInt32(int32(count)))
		default:
			reflected.Set(field, protoreflect.ValueOfInt64(count))
		}
		return nil
	}
	switch field.Kind() {
	case protoreflect.BoolKind:
		on, err := strconv.ParseBool(text)
		if err != nil {
			return errors.New(w.T("%s is on or off.", title))
		}
		reflected.Set(field, protoreflect.ValueOfBool(on))
	case protoreflect.StringKind:
		reflected.Set(field, protoreflect.ValueOfString(text))
	}
	return nil
}

// providersLimitFacts returns the overrides in limit, one fact for each field that is set, in the order the server gives the fields.
func providersLimitFacts(w *lang.Language, fields []*providerv1.LimitField, limit *providerv1.Limit) []kit.Fact {
	facts := make([]kit.Fact, 0, len(fields))
	for _, described := range fields {
		field := providersLimitFields.ByName(protoreflect.Name(described.GetName()))
		text := providersLimitText(limit, field)
		if text == "" {
			continue
		}
		whole, _ := providersLimitWhole(field)
		switch {
		case field.IsList():
			text = strings.ReplaceAll(text, "\n", ", ")
		case field.Kind() == protoreflect.BoolKind:
			on, _ := strconv.ParseBool(text)
			text = w.OnOff(on)
		case whole && described.GetKind() == providerv1.LimitFieldKind_LIMIT_FIELD_KIND_TOKENS:
			count, _ := strconv.ParseInt(text, 10, 64)
			text = w.T("%s tokens", w.Number(count))
		}
		facts = append(facts, kit.Fact{Name: cmp.Or(described.GetTitle(), described.GetName()), Value: text})
	}
	return facts
}

// providersLimitSummary lists the overrides in limit on one line, each as its field's title and its value.
func providersLimitSummary(w *lang.Language, fields []*providerv1.LimitField, limit *providerv1.Limit) string {
	facts := providersLimitFacts(w, fields, limit)
	parts := make([]string, 0, len(facts))
	for _, fact := range facts {
		parts = append(parts, w.As("label and value", "%s %s", fact.Name, kit.OneLine(fact.Value)))
	}
	return strings.Join(parts, ", ")
}

// limitsOff says why the overrides cannot be changed yet, and nothing when they can.
func (d providersDo) limitsOff() string {
	switch {
	case d.s.limits.Problem != "":
		return d.s.limits.Problem
	case !d.s.limits.Ready:
		return d.w.T("Overrides are still loading.")
	case len(d.s.limits.Value.GetFields()) == 0:
		return d.w.T("The server does not describe any overrides.")
	}
	return ""
}

// limits asks for the overrides of model of provider, or of all its models for an empty model, by the fields the server describes,
// and saves them. When every value is cleared, saving removes the overrides.
func (d providersDo) limits(provider *providerv1.Provider, model string) {
	name := provider.GetName()
	described := d.s.limits.Value.GetFields()
	held := providersLimitOf(d.s.limits.Value, name, model)
	automatic := d.w.T("Automatic")
	fields := make([]kit.Field, 0, len(described))
	for _, field := range described {
		descriptor := providersLimitFields.ByName(protoreflect.Name(field.GetName()))
		if descriptor == nil {
			continue
		}
		entry := kit.Field{Key: field.GetName(), Label: cmp.Or(field.GetTitle(), field.GetName()), Help: field.GetAbout(), Hint: automatic,
			Value: providersLimitText(held, descriptor)}
		switch {
		case descriptor.IsList() || field.GetKind() == providerv1.LimitFieldKind_LIMIT_FIELD_KIND_LIST:
			entry.Kind, entry.Hint = kit.FieldLong, d.w.T("One name on each line")
		case descriptor.Kind() == protoreflect.BoolKind:
			entry.Kind = kit.FieldChoice
			entry.Options = []kit.Option{{Value: "", Title: automatic}, {Value: "true", Title: d.w.T("On")}, {Value: "false", Title: d.w.T("Off")}}
		case len(field.GetChoices()) > 0:
			entry.Kind = kit.FieldChoice
			entry.Options = []kit.Option{{Value: "", Title: automatic}}
			known := entry.Value == ""
			for _, choice := range field.GetChoices() {
				entry.Options = append(entry.Options, kit.Option{Value: choice, Title: choice})
				known = known || choice == entry.Value
			}
			if !known {
				entry.Options = append(entry.Options, kit.Option{Value: entry.Value, Title: entry.Value})
			}
		}
		fields = append(fields, entry)
	}
	title := d.w.T("Overrides for %s", model)
	if model == "" {
		title = d.w.T("Overrides for every %s model", providersLabel(provider))
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: title, Fields: fields, Action: d.w.T("Save"), Close: close,
			About: d.w.T("An override replaces what icebath detects automatically for a model. Leave a field on Automatic to keep automatic detection."),
			Submit: func(_ context.Context, values map[string]string) error {
				limit := &providerv1.Limit{}
				if held != nil {
					limit = proto.Clone(held).(*providerv1.Limit)
				}
				limit.Provider, limit.Model, limit.ProviderTitle = name, model, ""
				reflected := limit.ProtoReflect()
				kept := false
				for _, field := range described {
					descriptor := providersLimitFields.ByName(protoreflect.Name(field.GetName()))
					if descriptor == nil {
						continue
					}
					if err := providersLimitSet(d.w, reflected, descriptor, cmp.Or(field.GetTitle(), field.GetName()), values[field.GetName()]); err != nil {
						return err
					}
					kept = kept || reflected.Has(descriptor)
				}
				var err error
				switch {
				case kept:
					_, err = providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.SetLimitResponse, error) {
						return service.SetLimit(ctx, &providerv1.SetLimitRequest{Profile: d.s.profile, Limit: limit})
					})
				case held != nil:
					_, err = providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.RemoveLimitResponse, error) {
						return service.RemoveLimit(ctx, &providerv1.RemoveLimitRequest{Profile: d.s.profile, Provider: name, Model: model})
					})
				}
				if err == nil {
					d.s.limits.Reload()
				}
				return err
			},
		})
	})
}

// clearOverrides removes the overrides and the timeouts the profile keeps for model of provider, after the user confirms it. An empty
// model clears the overrides that apply to all the provider's models.
func (d providersDo) clearOverrides(provider *providerv1.Provider, model string, limit, timed bool) {
	name := provider.GetName()
	what := model
	if model == "" {
		what = d.w.T("every %s model", providersLabel(provider))
	}
	d.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{
			Title: d.w.T("Clear the overrides for %s?", what), Danger: true, Action: d.w.T("Clear"), Close: close,
			About: d.w.T("icebath returns to automatic detection for limits and capabilities, and to the provider's default timeouts."),
			Run: func(context.Context) error {
				if limit {
					if _, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.RemoveLimitResponse, error) {
						return service.RemoveLimit(ctx, &providerv1.RemoveLimitRequest{Profile: d.s.profile, Provider: name, Model: model})
					}); err != nil {
						return err
					}
					d.s.limits.Reload()
				}
				if timed {
					if _, err := providersCall(d.app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.RemoveModelTimeoutsResponse, error) {
						return service.RemoveModelTimeouts(ctx, &providerv1.RemoveModelTimeoutsRequest{Profile: d.s.profile, Provider: name, Model: model})
					}); err != nil {
						return err
					}
					d.s.reload()
				}
				return nil
			},
		})
	})
}
