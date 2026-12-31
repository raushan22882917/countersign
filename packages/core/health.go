package core

// KeysVersion is the version of the program that runs on a user's computer.
const KeysVersion = "0.4.0"

// Health is all a computer says about itself, and only if its owner allowed it.
// Each check is "on", "off" or "unknown".
type Health struct {
	System     string `json:"system"`
	Disk       string `json:"disk"`
	Firewall   string `json:"firewall"`
	ScreenLock string `json:"screen_lock"`
	Updates    string `json:"updates"`
}

// Checks pairs each answer with what it is called.
func (h Health) Checks() [][2]string {
	return [][2]string{{"Disk encryption", h.Disk}, {"The firewall", h.Firewall}, {"The screen lock", h.ScreenLock}, {"Automatic updates", h.Updates}}
}
