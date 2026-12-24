package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/spf13/cobra"
)

type continueOptions struct {
	note       string
	extraCalls int
	noWait     bool
	timeout    time.Duration
}

func (o continueOptions) body(cmd *cobra.Command) ([]byte, error) {
	body := map[string]any{}
	if cmd.Flags().Changed("note") {
		body["note"] = o.note
	}
	if cmd.Flags().Changed("extra-calls") {
		if o.extraCalls < 1 || o.extraCalls > maxExtraCalls {
			return nil, usagef("--extra-calls must be 1 to %d", maxExtraCalls)
		}
		body["extra_calls"] = o.extraCalls
	}
	if len(body) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode the request: %w", err)
	}
	return encoded, nil
}

type retryOptions struct {
	noWait  bool
	timeout time.Duration
}

func (a *app) cancelCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "cancel <run-id>",
		Short: "Cancel a queued or running agent run",
		Long:  "cancel stops a queued or running agent run and keeps what it built so far.\nOnly the user who started the run, or a Superuser, can cancel it.",
		Args:  exactArgs(1, "one run id"),
		RunE:  a.runCancel,
	}
}

func (a *app) runCancel(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.do(cmd.Context(), http.MethodPost, "runs/"+id+"/cancel", nil, nil)
	if err != nil {
		return requestControlError(err, id)
	}
	envelope, err := decode[requestEnvelope](data)
	if err != nil {
		return err
	}
	out := a.output()
	if a.json {
		out.body(data)
		return nil
	}
	printRequest(out, envelope.Request)
	return nil
}

func (a *app) saveAnswerCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "save-answer <run-id>",
		Short: "Save the answer of an agent run as an observation",
		Long:  "save-answer files the answer a run gave to a plain question as an observation and prints its address.\nA question asked in chat or in a comment is answered on the run alone until you do this; only the user who started the run can, or a Superuser when it was about a dashboard.\nRunning it again prints the same observation.\nAn answer whose run read data only Admins can query, such as the audit trail, is saved in the folder of the dashboard or observation it was about when only Admins can read that folder, else in the built-in Audit folder; when neither is one only Admins can read, the server refuses it with restricted_answer.",
		Args:  exactArgs(1, "one run id"),
		RunE:  a.runSaveAnswer,
	}
}

func (a *app) runSaveAnswer(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	data, err := c.do(cmd.Context(), http.MethodPost, "runs/"+id+"/observation", nil, nil)
	if err != nil {
		return saveAnswerError(err, id)
	}
	saved, err := decode[savedAnswer](data)
	if err != nil {
		return err
	}
	out := a.output()
	if a.json {
		out.body(data)
		return nil
	}
	if saved.Replayed {
		out.line("Already an observation: %s", text(saved.URL))
		return nil
	}
	out.line("Saved as an observation: %s", text(saved.URL))
	return nil
}

type savedAnswer struct {
	ObservationID string `json:"observation_id"`
	URL           string `json:"url"`
	Replayed      bool   `json:"replayed"`
}

func saveAnswerError(err error, id string) error {
	var api *apiError
	if !errors.As(err, &api) {
		return err
	}
	switch {
	case api.status == http.StatusConflict && api.code == "no_answer":
		return fmt.Errorf("run %s has no answer to save", id)
	case api.status == http.StatusNotFound:
		return fmt.Errorf("run %s was not found, or it is not yours: only the user who started it can save its answer", id)
	case api.status == http.StatusForbidden:
		return errors.New("you may not file an observation: your role or your folders do not allow it")
	}
	return err
}

func (a *app) continueCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "continue <run-id>",
		Short: "Continue a stopped agent run",
		Long:  "continue starts a new run that takes over the build of a stopped one, waits like a prompt does and prints the dashboard address.\nAn investigation that stopped at its model-call budget continues with --extra-calls more calls, 20 when left out, into the same observation.\nOnly the user who started the run can continue it, or a Superuser when the run is not private.",
		Args:  exactArgs(1, "one run id"),
		RunE:  a.runContinue,
	}
	cmd.Flags().StringVar(&a.continuing.note, "note", "", "an instruction for the continued run")
	cmd.Flags().IntVar(&a.continuing.extraCalls, "extra-calls", maxExtraCalls, "for an investigation only: how many more model calls the new run gets, 1 to 20")
	cmd.Flags().BoolVar(&a.continuing.noWait, "no-wait", false, "print the new run id and exit without waiting")
	cmd.Flags().DurationVar(&a.continuing.timeout, "timeout", defaultTimeout, "stop waiting after this long; the run keeps running on the server")
	a.addOpenFlag(cmd)
	return cmd
}

func (a *app) runContinue(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	if a.continuing.timeout <= 0 {
		return usagef("--timeout must be positive")
	}
	body, err := a.continuing.body(cmd)
	if err != nil {
		return err
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	data, err := c.do(ctx, http.MethodPost, "runs/"+id+"/continue", nil, body)
	if err != nil {
		return requestControlError(err, id)
	}
	return a.reportQueued(ctx, c, data, a.continuing.noWait, a.continuing.timeout)
}

func (a *app) retryCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "retry <run-id>",
		Short: "Start a finished agent run again",
		Long:  "retry starts a new run with the same prompt as a finished one, waits like a prompt does and prints the result.\nAnyone who can see the run and may start that kind of run can retry it; the new run is yours.\nComment and suggestion runs cannot be retried.",
		Args:  exactArgs(1, "one run id"),
		RunE:  a.runRetry,
	}
	cmd.Flags().BoolVar(&a.retrying.noWait, "no-wait", false, "print the new run id and exit without waiting")
	cmd.Flags().DurationVar(&a.retrying.timeout, "timeout", defaultTimeout, "stop waiting after this long; the run keeps running on the server")
	a.addOpenFlag(cmd)
	return cmd
}

func (a *app) runRetry(cmd *cobra.Command, args []string) error {
	id, err := parseID(args[0])
	if err != nil {
		return err
	}
	if a.retrying.timeout <= 0 {
		return usagef("--timeout must be positive")
	}
	c, err := a.newClient()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	data, err := c.do(ctx, http.MethodPost, "runs/"+id+"/retry", nil, nil)
	if err != nil {
		return retryError(err, id)
	}
	return a.reportQueued(ctx, c, data, a.retrying.noWait, a.retrying.timeout)
}

func retryError(err error, id string) error {
	var api *apiError
	if !errors.As(err, &api) {
		return err
	}
	switch {
	case api.status == http.StatusForbidden:
		return fmt.Errorf("you may not start this kind of run on the dashboard of %s", id)
	case api.status == http.StatusConflict && api.code == "invalid_transition":
		var body struct {
			State string `json:"state"`
		}
		if json.Unmarshal(api.raw, &body) == nil && body.State != "" {
			return fmt.Errorf("run %s is %s and cannot be retried", id, text(body.State))
		}
	}
	return err
}

func requestControlError(err error, id string) error {
	var api *apiError
	if !errors.As(err, &api) {
		return err
	}
	if api.status == http.StatusForbidden {
		message := "only the requester or a Superuser can cancel or continue " + id
		if api.code != "" {
			message += " (" + api.code + ")"
		}
		return errors.New(message)
	}
	if api.status != http.StatusConflict {
		return err
	}
	switch api.code {
	case "request_finished":
		return fmt.Errorf("run %s already finished, so it cannot be canceled", id)
	case "not_continuable":
		var body struct {
			Reason string `json:"reason"`
		}
		if json.Unmarshal(api.raw, &body) == nil && body.Reason == "investigation" {
			return fmt.Errorf("run %s is an investigation that did not stop at its model-call budget, so it cannot be continued; observebase resume resumes one that failed on a model provider error", id)
		}
		return fmt.Errorf("run %s has no stopped build to continue: it did not fail, was saved, was already continued or lost its build", id)
	}
	return err
}
