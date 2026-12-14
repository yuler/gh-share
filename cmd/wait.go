package cmd

import (
	"fmt"
	"net/http"
	"time"
)

// waitForPage polls url until it returns HTTP 200 or the timeout elapses.
func waitForPage(url string, timeout time.Duration) error {
	client := &http.Client{Timeout: 10 * time.Second}
	deadline := time.Now().Add(timeout)
	for {
		if resp, err := client.Get(url); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out after %s waiting for %s", timeout, url)
		}
		time.Sleep(3 * time.Second)
	}
}
