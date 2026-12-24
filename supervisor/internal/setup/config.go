package setup

// Config is the non-secret supervisor configuration stored in config.json.
type Config struct {
	SchemaVersion             int              `json:"schemaVersion"`
	ZCode                     ZCodeConfig      `json:"zcode"`
	Connection                ConnectionConfig `json:"connection"`
	WorkspaceLimit            int              `json:"workspaceLimit"`
	MaxRoleClaimsPerWorkspace int              `json:"maxRoleClaimsPerWorkspace"`
	Mailbox                   MailboxConfig    `json:"mailbox"`
	Retention                 RetentionConfig  `json:"retention"`
	Lifecycle                 LifecycleConfig  `json:"lifecycle"`
	Logging                   LoggingConfig    `json:"logging"`
}

type ZCodeConfig struct {
	CLICommand string `json:"cliCommand"`
	Surface    string `json:"surface"`
}

type ConnectionConfig struct {
	ConnectTimeoutMS int `json:"connectTimeoutMs"`
	ReadyTimeoutMS   int `json:"readyTimeoutMs"`
	ProbeTimeoutMS   int `json:"probeTimeoutMs"`
	SendTimeoutMS    int `json:"sendTimeoutMs"`
}

type MailboxConfig struct {
	MaxPendingPerWorkspace            int   `json:"maxPendingPerWorkspace"`
	MaxPriorityPendingPerWorkspace    int   `json:"maxPriorityPendingPerWorkspace"`
	MaxDeliveredRetainedPerWorkspace  int   `json:"maxDeliveredRetainedPerWorkspace"`
	MaxDeadLetterRetainedPerWorkspace int   `json:"maxDeadLetterRetainedPerWorkspace"`
	MaxBodyChars                      int   `json:"maxBodyChars"`
	MaxMessageBytes                   int   `json:"maxMessageBytes"`
	MaxBytesPerWorkspace              int64 `json:"maxBytesPerWorkspace"`
	ReservedPriorityBytesPerWorkspace int64 `json:"reservedPriorityBytesPerWorkspace"`
}

type RetentionConfig struct {
	MaxBytesAllWorkspaces              int64 `json:"maxBytesAllWorkspaces"`
	ReservedPriorityBytesAllWorkspaces int64 `json:"reservedPriorityBytesAllWorkspaces"`
	MaxEventBytesPerWorkspace          int64 `json:"maxEventBytesPerWorkspace"`
	MaxEventFileBytes                  int64 `json:"maxEventFileBytes"`
	MaxConcurrentRecoveryOperations    int   `json:"maxConcurrentRecoveryOperations"`
}

type LifecycleConfig struct {
	Enabled              bool `json:"enabled"`
	ProbeIntervalSeconds int  `json:"probeIntervalSeconds"`
	BaseBackoffSeconds   int  `json:"baseBackoffSeconds"`
	MaxBackoffSeconds    int  `json:"maxBackoffSeconds"`
}

type LoggingConfig struct {
	IncludeMessageText bool  `json:"includeMessageText"`
	MaxFileBytes       int64 `json:"maxFileBytes"`
	MaxFiles           int   `json:"maxFiles"`
}

// DefaultConfig returns the version-one defaults. An optional CLI command sets
// zcode.cliCommand; all other values are fixed by the configuration contract.
func DefaultConfig(cliCommand ...string) Config {
	command := ""
	if len(cliCommand) != 0 {
		command = cliCommand[0]
	}
	return Config{
		SchemaVersion: 1,
		ZCode: ZCodeConfig{
			CLICommand: command,
			Surface:    "desktop",
		},
		Connection: ConnectionConfig{
			ConnectTimeoutMS: 10000,
			ReadyTimeoutMS:   60000,
			ProbeTimeoutMS:   250,
			SendTimeoutMS:    60000,
		},
		WorkspaceLimit:            50,
		MaxRoleClaimsPerWorkspace: 10,
		Mailbox: MailboxConfig{
			MaxPendingPerWorkspace:            100,
			MaxPriorityPendingPerWorkspace:    20,
			MaxDeliveredRetainedPerWorkspace:  500,
			MaxDeadLetterRetainedPerWorkspace: 200,
			MaxBodyChars:                      4000,
			MaxMessageBytes:                   16384,
			MaxBytesPerWorkspace:              536870912,
			ReservedPriorityBytesPerWorkspace: 67108864,
		},
		Retention: RetentionConfig{
			MaxBytesAllWorkspaces:              1073741824,
			ReservedPriorityBytesAllWorkspaces: 268435456,
			MaxEventBytesPerWorkspace:          134217728,
			MaxEventFileBytes:                  1048576,
			MaxConcurrentRecoveryOperations:    10,
		},
		Lifecycle: LifecycleConfig{
			Enabled:              false,
			ProbeIntervalSeconds: 30,
			BaseBackoffSeconds:   5,
			MaxBackoffSeconds:    300,
		},
		Logging: LoggingConfig{
			IncludeMessageText: false,
			MaxFileBytes:       10485760,
			MaxFiles:           5,
		},
	}
}
