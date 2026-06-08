package repo

import (
	"fmt"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
)

// Clone-URL copy keybinds: yank the repo's clone command to the clipboard
// (OSC52 over SSH) without reaching for the mouse.
var (
	copyCloneSSH = key.NewBinding(
		key.WithKeys("y"),
		key.WithHelp("y", "copy ssh clone"),
	)
	copyCloneHTTP = key.NewBinding(
		key.WithKeys("Y"),
		key.WithHelp("Y", "copy http clone"),
	)
)

// copyCloneURL copies the repo's clone command — SSH, or HTTP when http is
// true — to the clipboard, reusing the CopyMsg path so the status bar confirms
// it. Honors HideCloneCmd (CloneCmd returns "" then, and we do nothing).
func (r *Repo) copyCloneURL(http bool) tea.Cmd {
	if r.selectedRepo == nil {
		return nil
	}
	cfg := r.common.Config()
	if cfg == nil {
		return nil
	}
	publicURL, label := cfg.SSH.PublicURL, "SSH"
	if http {
		publicURL, label = cfg.HTTP.PublicURL, "HTTP"
	}
	cmd := r.common.CloneCmd(publicURL, r.selectedRepo.Name())
	if cmd == "" {
		return nil
	}
	return copyCmd(cmd, fmt.Sprintf("%s clone command copied to clipboard", label))
}
