package slash

import (
	"errors"
	"strings"

	"github.com/lotekrelay/icebath/v2/internal/config"
)

// stop stops the runs in flight for the job named at the start of rest, by its ID or its name with any spaces in it, giving the words
// after the name as the reason.
func (c commands) stop(cfg *config.Config, rest string) (string, error) {
	if strings.TrimSpace(rest) == "" {
		return "", errors.New("Usage: /cron stop <job> [<reason>]. Run /cron list to see jobs.")
	}
	job, why, err := c.named(cfg, rest)
	if err != nil {
		return "", err
	}
	stopped, err := c.scheduler.Stop(cfg, job.ID, why)
	if err != nil {
		return "", err
	}
	return stopped.Message(), nil
}
