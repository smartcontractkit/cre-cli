package datadog

import "time"

type TestHooks struct {
	StdinIsTTY   bool
	StdinTimeout time.Duration
	LookupEnv    func(string) (string, bool)
	PromptSecret func(string, func(string) error) (string, error)
	SelectSite   func() (string, error)
	Confirm      func(string) (bool, error)
}

func SetTestHooks(h *Handler, hooks TestHooks) {
	h.stdinIsTTY = hooks.StdinIsTTY
	if hooks.StdinTimeout > 0 {
		h.stdinTimeout = hooks.StdinTimeout
	}
	if hooks.LookupEnv != nil {
		h.lookupEnv = hooks.LookupEnv
	}
	if hooks.PromptSecret != nil {
		h.promptSecret = hooks.PromptSecret
	}
	if hooks.SelectSite != nil {
		h.selectSite = hooks.SelectSite
	}
	if hooks.Confirm != nil {
		h.confirm = hooks.Confirm
	}
}
