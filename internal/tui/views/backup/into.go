package backup

import (
	"context"
	"strings"

	"github.com/google/uuid"

	migratev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// unmade is the error for an import into a profile that does not exist.
type unmade struct{ name string }

func (e *unmade) Error() string {
	return kit.T("The profile %s does not exist. Create it to plan the import, or choose another profile on the \"Options\" tab.", e.name)
}

// ready returns an error if the import's target profile has to be created first. The server can plan for a missing profile, but doing so
// creates files in the profile's folder, and an import cannot create a profile when its folder already exists.
func ready(ctx context.Context, env *kit.Env, wanted *migratev1.Ask) error {
	name := strings.ToLower(strings.TrimSpace(wanted.GetInto()))
	if name == "" {
		return nil
	}
	listed, err := profilev1connect.NewProfileServiceClient(env.Conn()).List(ctx, &profilev1.ListRequest{})
	if err != nil {
		return err
	}
	for _, p := range listed.GetProfiles() {
		if p.GetName() == name {
			return nil
		}
	}
	return &unmade{name: name}
}

// makeProfile creates a profile for an import. It does not copy keys from other profiles, which matches the server's own behavior.
func makeProfile(ctx context.Context, env *kit.Env, name string) error {
	_, err := profilev1connect.NewProfileServiceClient(env.Conn()).Create(ctx, &profilev1.CreateRequest{
		Name: name, NoCredentials: true, RequestId: uuid.NewString(),
	})
	if err == nil {
		env.Done(kit.T("Created the profile %s", name))
	}
	return err
}
