package tui

// by describes how the client makes a call when it does not build the request itself. Either a client library helper makes the
// call, and the client has to use that helper somewhere, or the client never makes the call, for the given reason.
type by struct {
	helper string // Helper name in the client's code
	why    string // Why the client never makes the call
}

// reach lists the server calls that the client makes through the client library, and the calls that a client should not make.
var reach = map[string]by{
	// Joining a server and staying connected to it.
	"ServerService.Hello":        {helper: "icebath.Connect"},
	"ServerService.Declare":      {helper: "icebath.Connect"},
	"ServerService.Hosting":      {helper: "icebath.Connect"},
	"ProfileService.Attend":      {helper: "icebath.Connect"},
	"ServerService.Activity":     {helper: "Presence"},
	"LanguageService.Carry":      {helper: "Carry"},
	"DeviceService.Serve":        {helper: "DeviceOptions"},
	"DoctorClientService.Asks":   {helper: "icebath.Own"},
	"DoctorClientService.Answer": {helper: "icebath.Own"},
	"StatusClientService.Asks":   {helper: "icebath.Own"},
	"StatusClientService.Answer": {helper: "icebath.Own"},
	"SignInService.Start":        {helper: "SignInOptions"},

	// Streams that views follow.
	"AgentService.Watch":     {helper: "FollowSession"},
	"AgentService.Ongoing":   {helper: "FollowOngoing"},
	"SessionService.Watch":   {helper: "FollowSessions"},
	"ConfigService.Watch":    {helper: "FollowSettings"},
	"ConfigService.SetAll":   {helper: "SaveSettings"},
	"LogsService.Follow":     {helper: "FollowLog"},
	"ExtensionService.Watch": {helper: "FollowExtensions"},
	"VoiceService.Watch":     {helper: "FollowConversation"},
	"RoomsService.Log":       {helper: "Earlier"},

	// File uploads and downloads.
	"SessionService.Upload":    {helper: "UploadSessions"},
	"ProfileService.Export":    {helper: "SaveExport"},
	"ProfileService.Upload":    {helper: "UploadProfile"},
	"BackupService.Download":   {helper: "SaveBackup"},
	"BackupService.Upload":     {helper: "UploadBackup"},
	"BackupService.UploadPart": {helper: "UploadBackup"},
	"RoomsService.Download":    {helper: "SaveRoomFile"},
	"RoomsService.Upload":      {helper: "UploadRoomFile"},

	// Widgets, and speech on this computer.
	"WidgetService.Press":      {helper: "OpenWidget"},
	"WidgetService.Render":     {helper: "OpenWidget"},
	"WidgetService.Tick":       {helper: "OpenWidget"},
	"SpeechService.Speak":      {helper: "ReadAloud"},
	"SpeechService.Listen":     {helper: "Dictate"},
	"SpeechService.Feed":       {helper: "Dictate"},
	"SpeechService.Arm":        {helper: "ListenForWake"},
	"SpeechService.FeedWake":   {helper: "ListenForWake"},
	"SpeechService.Disarm":     {helper: "ListenForWake"},
	"SpeechService.PauseWake":  {helper: "ListenForWake"},
	"SpeechService.ResumeWake": {helper: "ListenForWake"},

	"McpService.Serve": {why: "It carries the standard input and output of a program that an MCP host starts. This program uses them for its " +
		"terminal, and without a terminal it runs the server. The MCP servers view gives such hosts the endpoint's address and key."},
}
