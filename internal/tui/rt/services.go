package rt

import (
	connect "connectrpc.com/connect/v2"

	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1/botdesktopv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/debug/v1/debugv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/diagnostics/v1/diagnosticsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1/doctorv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1/extensionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1/accessv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1/gatewayv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1/installv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1/languagesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1/logsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/machine/v1/machinev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1/memoryv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/migrate/v1/migratev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/monitoring/v1/monitoringv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1/pausev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1/peersv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1/batchv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1/botsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1/checkpointsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/codexappserver/v1/codexappserverv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/computeruse/v1/computerusev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/connector/v1/connectorv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1/curatorv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/design/v1/designv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/device/v1/devicev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1/diskcleanupv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/egress/v1/egressv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1/generatev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1/googlemeetv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lines/v1/linesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1/loopsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1/lspv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1/messagingv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1/nemorelayv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1/petv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1/projectsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1/relayv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1/securityguidancev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/spotify/v1/spotifyv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1/teamspipelinev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/verify/v1/verifyv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1/webv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1/webhooksv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1/workspacev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1/worktreesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/prompt/v1/promptv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/proxy/v1/proxyv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1/referencesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1/remotev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1/securityv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1/serverv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1/shellpathv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1/slashv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1/statusv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1/trajectoriesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/uninstall/v1/uninstallv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1/updatev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1/vaultv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
)

// Services holds ConnectRPC v2 clients bound directly to icebath.Client.Conn() for all 88 server services.
// Because Client.Conn() uses an internal switching transport, every client stays valid across server moves.
type Services struct {
	Approvals        approvalsv1connect.ApprovalsServiceClient
	Backup           backupv1connect.BackupServiceClient
	Desktop          botdesktopv1connect.DesktopServiceClient
	Config           configv1connect.ConfigServiceClient
	Debug            debugv1connect.DebugServiceClient
	Diagnostics      diagnosticsv1connect.DiagnosticsServiceClient
	DoctorClient     doctorv1connect.DoctorClientServiceClient
	Doctor           doctorv1connect.DoctorServiceClient
	Extensions       extensionsv1connect.ExtensionServiceClient
	Widgets          extensionsv1connect.WidgetServiceClient
	Access           accessv1connect.AccessServiceClient
	Gateway          gatewayv1connect.GatewayServiceClient
	Daemon           installv1connect.DaemonServiceClient
	Language         languagesv1connect.LanguageServiceClient
	Logs             logsv1connect.LogsServiceClient
	Machine          machinev1connect.MachineServiceClient
	Memory           memoryv1connect.MemoryServiceClient
	Migrate          migratev1connect.MigrateServiceClient
	Monitoring       monitoringv1connect.MonitoringServiceClient
	Packages         packagesv1connect.PackageServiceClient
	Pause            pausev1connect.PauseServiceClient
	Peers            peersv1connect.PeersServiceClient
	Agent            agentv1connect.AgentServiceClient
	Batch            batchv1connect.BatchServiceClient
	Bots             botsv1connect.BotsServiceClient
	Browser          browserv1connect.BrowserServiceClient
	Checkpoints      checkpointsv1connect.CheckpointServiceClient
	CodexApp         codexappserverv1connect.CodexAppServiceClient
	ComputerUse      computerusev1connect.ComputerUseServiceClient
	Connector        connectorv1connect.ConnectorServiceClient
	Cron             cronv1connect.CronServiceClient
	Curator          curatorv1connect.CuratorServiceClient
	Design           designv1connect.DesignServiceClient
	Device           devicev1connect.DeviceServiceClient
	DiskCleanup      diskcleanupv1connect.DiskCleanupServiceClient
	Egress           egressv1connect.EgressServiceClient
	Generate         generatev1connect.GenerateServiceClient
	Meet             googlemeetv1connect.MeetServiceClient
	Hooks            hooksv1connect.HooksServiceClient
	Kanban           kanbanv1connect.KanbanServiceClient
	Lines            linesv1connect.LineServiceClient
	LocalModels      llamacppv1connect.LocalModelsServiceClient
	Loops            loopsv1connect.LoopsServiceClient
	LSP              lspv1connect.LspServiceClient
	MCP              mcpv1connect.McpServiceClient
	Messaging        messagingv1connect.MessagingServiceClient
	NemoRelay        nemorelayv1connect.NemoRelayServiceClient
	Pet              petv1connect.PetServiceClient
	Projects         projectsv1connect.ProjectServiceClient
	Relay            relayv1connect.RelayServiceClient
	Rooms            roomsv1connect.RoomsServiceClient
	SecurityGuidance securityguidancev1connect.SecurityGuidanceServiceClient
	Skills           skillsv1connect.SkillsServiceClient
	Spotify          spotifyv1connect.SpotifyServiceClient
	TeamsPipeline    teamspipelinev1connect.TeamsPipelineServiceClient
	Verify           verifyv1connect.VerifyServiceClient
	Web              webv1connect.WebServiceClient
	Webhooks         webhooksv1connect.WebhooksServiceClient
	Workspace        workspacev1connect.WorkspaceServiceClient
	Worktrees        worktreesv1connect.WorktreeServiceClient
	Profiles         profilev1connect.ProfileServiceClient
	Prompt           promptv1connect.PromptServiceClient
	Providers        providerv1connect.ProviderServiceClient
	SignInProxy      proxyv1connect.SignInProxyServiceClient
	References       referencesv1connect.ReferencesServiceClient
	Remote           remotev1connect.RemoteServiceClient
	Runner           runnerv1connect.RunnerServiceClient
	Secrets          secretsv1connect.SecretServiceClient
	Security         securityv1connect.SecurityServiceClient
	Server           serverv1connect.ServerServiceClient
	Sessions         sessionsv1connect.SessionServiceClient
	ChatApps         setupv1connect.ChatAppsServiceClient
	Setup            setupv1connect.SetupServiceClient
	ShellPath        shellpathv1connect.ShellPathServiceClient
	SignIn           signinv1connect.SignInServiceClient
	Slash            slashv1connect.SlashServiceClient
	Speech           speechv1connect.SpeechServiceClient
	Voice            speechv1connect.VoiceServiceClient
	StatusClient     statusv1connect.StatusClientServiceClient
	Status           statusv1connect.StatusServiceClient
	Backend          terminalv1connect.BackendServiceClient
	Processes        terminalv1connect.ProcessServiceClient
	Sudo             terminalv1connect.SudoServiceClient
	Tools            toolsv1connect.ToolServiceClient
	Trajectories     trajectoriesv1connect.TrajectoriesServiceClient
	Uninstall        uninstallv1connect.UninstallServiceClient
	Update           updatev1connect.UpdateServiceClient
	Vault            vaultv1connect.VaultServiceClient
	Webapp           webappv1connect.WebappServiceClient
}

// NewServices constructs all 88 ConnectRPC v2 clients from a single icebath.Client.Conn().
func NewServices(conn *connect.Client) *Services {
	if conn == nil {
		return &Services{}
	}
	return &Services{
		Approvals:        approvalsv1connect.NewApprovalsServiceClient(conn),
		Backup:           backupv1connect.NewBackupServiceClient(conn),
		Desktop:          botdesktopv1connect.NewDesktopServiceClient(conn),
		Config:           configv1connect.NewConfigServiceClient(conn),
		Debug:            debugv1connect.NewDebugServiceClient(conn),
		Diagnostics:      diagnosticsv1connect.NewDiagnosticsServiceClient(conn),
		DoctorClient:     doctorv1connect.NewDoctorClientServiceClient(conn),
		Doctor:           doctorv1connect.NewDoctorServiceClient(conn),
		Extensions:       extensionsv1connect.NewExtensionServiceClient(conn),
		Widgets:          extensionsv1connect.NewWidgetServiceClient(conn),
		Access:           accessv1connect.NewAccessServiceClient(conn),
		Gateway:          gatewayv1connect.NewGatewayServiceClient(conn),
		Daemon:           installv1connect.NewDaemonServiceClient(conn),
		Language:         languagesv1connect.NewLanguageServiceClient(conn),
		Logs:             logsv1connect.NewLogsServiceClient(conn),
		Machine:          machinev1connect.NewMachineServiceClient(conn),
		Memory:           memoryv1connect.NewMemoryServiceClient(conn),
		Migrate:          migratev1connect.NewMigrateServiceClient(conn),
		Monitoring:       monitoringv1connect.NewMonitoringServiceClient(conn),
		Packages:         packagesv1connect.NewPackageServiceClient(conn),
		Pause:            pausev1connect.NewPauseServiceClient(conn),
		Peers:            peersv1connect.NewPeersServiceClient(conn),
		Agent:            agentv1connect.NewAgentServiceClient(conn),
		Batch:            batchv1connect.NewBatchServiceClient(conn),
		Bots:             botsv1connect.NewBotsServiceClient(conn),
		Browser:          browserv1connect.NewBrowserServiceClient(conn),
		Checkpoints:      checkpointsv1connect.NewCheckpointServiceClient(conn),
		CodexApp:         codexappserverv1connect.NewCodexAppServiceClient(conn),
		ComputerUse:      computerusev1connect.NewComputerUseServiceClient(conn),
		Connector:        connectorv1connect.NewConnectorServiceClient(conn),
		Cron:             cronv1connect.NewCronServiceClient(conn),
		Curator:          curatorv1connect.NewCuratorServiceClient(conn),
		Design:           designv1connect.NewDesignServiceClient(conn),
		Device:           devicev1connect.NewDeviceServiceClient(conn),
		DiskCleanup:      diskcleanupv1connect.NewDiskCleanupServiceClient(conn),
		Egress:           egressv1connect.NewEgressServiceClient(conn),
		Generate:         generatev1connect.NewGenerateServiceClient(conn),
		Meet:             googlemeetv1connect.NewMeetServiceClient(conn),
		Hooks:            hooksv1connect.NewHooksServiceClient(conn),
		Kanban:           kanbanv1connect.NewKanbanServiceClient(conn),
		Lines:            linesv1connect.NewLineServiceClient(conn),
		LocalModels:      llamacppv1connect.NewLocalModelsServiceClient(conn),
		Loops:            loopsv1connect.NewLoopsServiceClient(conn),
		LSP:              lspv1connect.NewLspServiceClient(conn),
		MCP:              mcpv1connect.NewMcpServiceClient(conn),
		Messaging:        messagingv1connect.NewMessagingServiceClient(conn),
		NemoRelay:        nemorelayv1connect.NewNemoRelayServiceClient(conn),
		Pet:              petv1connect.NewPetServiceClient(conn),
		Projects:         projectsv1connect.NewProjectServiceClient(conn),
		Relay:            relayv1connect.NewRelayServiceClient(conn),
		Rooms:            roomsv1connect.NewRoomsServiceClient(conn),
		SecurityGuidance: securityguidancev1connect.NewSecurityGuidanceServiceClient(conn),
		Skills:           skillsv1connect.NewSkillsServiceClient(conn),
		Spotify:          spotifyv1connect.NewSpotifyServiceClient(conn),
		TeamsPipeline:    teamspipelinev1connect.NewTeamsPipelineServiceClient(conn),
		Verify:           verifyv1connect.NewVerifyServiceClient(conn),
		Web:              webv1connect.NewWebServiceClient(conn),
		Webhooks:         webhooksv1connect.NewWebhooksServiceClient(conn),
		Workspace:        workspacev1connect.NewWorkspaceServiceClient(conn),
		Worktrees:        worktreesv1connect.NewWorktreeServiceClient(conn),
		Profiles:         profilev1connect.NewProfileServiceClient(conn),
		Prompt:           promptv1connect.NewPromptServiceClient(conn),
		Providers:        providerv1connect.NewProviderServiceClient(conn),
		SignInProxy:      proxyv1connect.NewSignInProxyServiceClient(conn),
		References:       referencesv1connect.NewReferencesServiceClient(conn),
		Remote:           remotev1connect.NewRemoteServiceClient(conn),
		Runner:           runnerv1connect.NewRunnerServiceClient(conn),
		Secrets:          secretsv1connect.NewSecretServiceClient(conn),
		Security:         securityv1connect.NewSecurityServiceClient(conn),
		Server:           serverv1connect.NewServerServiceClient(conn),
		Sessions:         sessionsv1connect.NewSessionServiceClient(conn),
		ChatApps:         setupv1connect.NewChatAppsServiceClient(conn),
		Setup:            setupv1connect.NewSetupServiceClient(conn),
		ShellPath:        shellpathv1connect.NewShellPathServiceClient(conn),
		SignIn:           signinv1connect.NewSignInServiceClient(conn),
		Slash:            slashv1connect.NewSlashServiceClient(conn),
		Speech:           speechv1connect.NewSpeechServiceClient(conn),
		Voice:            speechv1connect.NewVoiceServiceClient(conn),
		StatusClient:     statusv1connect.NewStatusClientServiceClient(conn),
		Status:           statusv1connect.NewStatusServiceClient(conn),
		Backend:          terminalv1connect.NewBackendServiceClient(conn),
		Processes:        terminalv1connect.NewProcessServiceClient(conn),
		Sudo:             terminalv1connect.NewSudoServiceClient(conn),
		Tools:            toolsv1connect.NewToolServiceClient(conn),
		Trajectories:     trajectoriesv1connect.NewTrajectoriesServiceClient(conn),
		Uninstall:        uninstallv1connect.NewUninstallServiceClient(conn),
		Update:           updatev1connect.NewUpdateServiceClient(conn),
		Vault:            vaultv1connect.NewVaultServiceClient(conn),
		Webapp:           webappv1connect.NewWebappServiceClient(conn),
	}
}
