package images

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	generatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1/generatev1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func TestMain(m *testing.M) { harness.Main(m) }

func start(t *testing.T, size style.Size, light bool, prepare func(string, link.Conn)) *harness.Rig {
	t.Helper()
	r := harness.Start(t, harness.Options{Prepare: prepare, Places: []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{Page()}}}, Size: size, Light: light})
	r.See("OpenAI")
	return r
}

func read(r *harness.Rig, kind generatev1.Kind) *generatev1.ListResponse {
	r.T.Helper()
	all, err := generatev1connect.NewGenerateServiceClient(r.Conn).List(context.Background(), &generatev1.ListRequest{Kind: kind})
	if err != nil {
		r.T.Fatal(err)
	}
	return all
}

func pick(r *harness.Rig, words string) {
	r.T.Helper()
	r.Keys("/", "end", "ctrl+u")
	r.Type(words)
	r.Keys("enter")
	r.Until("the list to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
	if r.Screen().W < 100 {
		r.Keys("enter")
	}
}

// The page says why no picture can be made. A service is chosen without its key, which shows as a failure, with a model of its own list,
// and set back.
func TestChoose(t *testing.T) {
	for name, size := range map[string]style.Size{"wide": harness.Wide, "small": harness.Small} {
		t.Run(name, func(t *testing.T) {
			r := start(t, size, false, nil)
			why := read(r, images).GetHindrance()
			if why == "" {
				t.Fatal("The server can make pictures without an account.")
			}
			r.See(strings.Join(strings.Fields(why)[:3], " "))
			r.Shot("images-" + name)
			account := connect(t, r.Conn, catalog(t))
			r.Keys("2", "1") // The page reads again as the person comes back to it.
			r.See("Images are made by DeepInfra")
			pick(r, "DeepInfra")
			r.TabTo("button", "Use it")
			r.Keys("enter")
			r.Until("the server to choose it", func() bool { return read(r, images).GetChosen() == "deepinfra" })
			r.See("Choose automatically")
			r.Keys("m")
			r.See("The model of")
			r.See("The service's default")
			r.See("Slow and exact")
			r.Until("the list to have the keyboard", func() bool { return r.Focus() == "listbox Models" })
			r.Shot("images-models-" + name)
			r.Keys("down", "enter")
			var setting string
			for _, s := range read(r, images).GetServices() {
				if s.GetName() == "deepinfra" {
					setting = s.GetModelSetting()
				}
			}
			r.Until("the server to have the model", func() bool {
				got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(context.Background(), &configv1.GetRequest{Key: setting})
				return err == nil && strings.Contains(got.GetSetting().GetValue(), "studio/fast")
			})
			r.Gone("The model of")
			r.See("studio/fast")
			r.Shot("images-chosen-" + name)
			if _, err := providerv1connect.NewProviderServiceClient(r.Conn).Remove(context.Background(), &providerv1.RemoveRequest{Provider: account}); err != nil {
				t.Fatal(err)
			}
			if size == harness.Small {
				r.Keys("esc")
			}
			r.Keys("2", "1")
			r.See("Chosen: ")
			r.Gone("Loading")
			r.Shot("images-lost-key-" + name)
			r.Keys("a")
			r.Until("the server to choose by itself", func() bool { return read(r, images).GetChosen() == "" })
			r.Gone("Chosen: ")
		})
	}
}

// catalog is a stand-in for the address DeepInfra lists its models at.
func catalog(t *testing.T) string {
	t.Helper()
	there := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if q.URL.Path != "/models/list" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, "{}")
			return
		}
		_, _ = io.WriteString(w, `[{"model_name":"studio/fast","display_name":"Fast","type":"text-to-image","description":"Quick drafts"},
			{"model_name":"studio/fine","display_name":"Fine","type":"text-to-image","description":"Slow and exact"}]`)
	}))
	t.Cleanup(there.Close)
	return there.URL
}

// connect gives the profile an account of DeepInfra at the stand-in and returns the name of the provider.
func connect(t *testing.T, conn link.Conn, address string) string {
	t.Helper()
	made, err := providerv1connect.NewProviderServiceClient(conn).Connect(context.Background(), &providerv1.ConnectRequest{Spec: "deepinfra", BaseUrl: address + "/v1", Fields: map[string]string{"api_key": "sk-test-0123456789abcdefghij"}})
	if err != nil {
		t.Fatal(err)
	}
	return made.GetProvider().GetName()
}

// A service that lists no models takes the ID the person types.
func TestTyped(t *testing.T) {
	r := start(t, harness.Small, false, nil)
	pick(r, "FAL")
	r.Keys("m")
	r.See("The service lists no models")
	r.Type("fal-ai/one")
	r.Shot("images-typed-small")
	r.Keys("enter")
	r.Gone("The service lists no models")
	r.See("fal-ai/one")
	for _, s := range read(r, images).GetServices() {
		if s.GetName() == "fal" {
			got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(context.Background(), &configv1.GetRequest{Key: s.GetModelSetting()})
			if err != nil || !strings.Contains(got.GetSetting().GetValue(), "fal-ai/one") {
				t.Fatalf("The server has %v, %v", got, err)
			}
		}
	}
}

// Videos are turned on and off, and a service without its key leads to the setting.
func TestVideos(t *testing.T) {
	r := start(t, harness.Wide, true, nil)
	r.Keys("2")
	r.See("Turn videos")
	was := read(r, videos).GetOn()
	r.Shot("videos-light")
	r.Keys("t")
	r.Until("the server to turn them", func() bool { return read(r, videos).GetOn() != was })
	r.See(map[bool]string{true: "Turn videos on", false: "Turn videos off"}[was])
	r.Keys("t")
	r.Until("the server to turn them back", func() bool { return read(r, videos).GetOn() == was })
	pick(r, "FAL")
	r.Keys("y")
	r.See("FAL_KEY")
	r.Keys("esc")
	r.See("Get a key")
	r.Keys("1")
	r.See("Images from the Meta")
	pick(r, "OpenAI")
	r.Keys("i")
	r.See("Sign in to OpenAI")
	r.Until("the ways to have the keyboard", func() bool { return r.Focus() == "listbox Ways to sign in" })
	r.Shot("images-signin-light")
}
