package tray

import _ "embed"

var (
	//go:embed assets/starting.png
	startingIcon []byte
	//go:embed assets/healthy.png
	healthyIcon []byte
	//go:embed assets/degraded.png
	degradedIcon []byte
	//go:embed assets/paused.png
	pausedIcon []byte
	//go:embed assets/offline.png
	offlineIcon []byte
)

func iconPNG(state State) []byte {
	switch validState(state) {
	case StateHealthy:
		return healthyIcon
	case StateDegraded:
		return degradedIcon
	case StatePaused:
		return pausedIcon
	case StateOffline:
		return offlineIcon
	default:
		return startingIcon
	}
}
