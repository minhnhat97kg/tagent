package board

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"tagent/internal/tmux"
)

// EnsureScraper starts the singleton scraper and its queue consumer unless one is already running.
func EnsureScraper() error {
	if v, _ := tmux.GetOption("@agent_scrape"); v == "off" {
		return nil
	}
	v, _ := tmux.GetOption("@agent_scrape_pid")
	pid, _ := strconv.Atoi(v)
	if pid > 0 && syscall.Kill(pid, 0) == nil {
		return nil
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, "scrape")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
