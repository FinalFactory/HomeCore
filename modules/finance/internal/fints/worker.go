package fints

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os/exec"

	"github.com/homecore/homecore/modules/finance/internal/ingest"
)

//go:embed banks.json
var directory []byte

type Bank struct {
	Name string `json:"name"`
	BIC  string `json:"bic"`
	URL  string `json:"url"`
}

func Lookup(blz string) Bank {
	var banks map[string]Bank
	if json.Unmarshal(directory, &banks) != nil {
		return Bank{}
	}
	return banks[blz]
}

type Credentials struct {
	Login    string `json:"login"`
	PIN      string `json:"pin"`
	ClientID string `json:"client_id"`
	Secret   string `json:"client_secret"`
}

type Request struct {
	Action string `json:"action"`
	Credentials
	BLZ       string `json:"blz"`
	URL       string `json:"url"`
	Product   string `json:"product_id"`
	Mechanism string `json:"tan_mechanism"`
	State     string `json:"state_blob"`
	Paused    string `json:"paused_dialog_blob"`
	Start     string `json:"start"`
	Statement []byte `json:"statement,omitempty"`
}

type Result struct {
	AuthError    bool             `json:"auth_error"`
	Failed       bool             `json:"error"`
	State        string           `json:"state_blob"`
	Paused       string           `json:"paused_dialog_blob"`
	Challenge    string           `json:"challenge_text"`
	Decoupled    bool             `json:"is_decoupled"`
	Accounts     []ingest.Account `json:"accounts"`
	Transactions []ingest.Entry   `json:"transactions"`
}

type Runner interface {
	Run(context.Context, Request) (Result, error)
}

type Worker struct{}

func (Worker) Run(ctx context.Context, r Request) (Result, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return Result{}, err
	}
	cmd := exec.CommandContext(ctx, "/opt/finance/bin/python", "-IB", "/app/workers/fints_worker.py")
	cmd.Env = []string{"LANG=C.UTF-8"}
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.Output()
	var result Result
	if err != nil || json.Unmarshal(out, &result) != nil {
		return Result{}, errors.New("worker unavailable")
	}
	return result, nil
}
