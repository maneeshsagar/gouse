//go:build integration

package browser_test

import (
	"context"
	"testing"
	"time"

	"github.com/maneeshsagar/gouse/internal/browser"
)

func TestLaunchAndNavigate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	s, err := browser.Launch(ctx, browser.Config{})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	defer s.Close()

	tab, err := s.AcquireTab(ctx)
	if err != nil {
		t.Fatalf("AcquireTab: %v", err)
	}
	defer tab.Release(ctx)

	if err := tab.Navigate(ctx, "about:blank"); err != nil {
		t.Fatalf("Navigate: %v", err)
	}

	if err := browser.WaitReady(ctx, tab); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
}

func TestTabPoolExhaustion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	s, err := browser.Launch(ctx, browser.Config{WarmTabs: 2})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	defer s.Close()

	// Acquire more tabs than pool size; excess must open new tabs rather than block.
	tabs := make([]*browser.Tab, 5)
	for i := range tabs {
		tab, err := s.AcquireTab(ctx)
		if err != nil {
			t.Fatalf("AcquireTab %d: %v", i, err)
		}
		tabs[i] = tab
	}
	for _, tab := range tabs {
		tab.Release(ctx)
	}
}

func TestScreenshot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	s, err := browser.Launch(ctx, browser.Config{})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	defer s.Close()

	tab, err := s.AcquireTab(ctx)
	if err != nil {
		t.Fatalf("AcquireTab: %v", err)
	}
	defer tab.Release(ctx)

	data, err := tab.Screenshot(ctx, 75)
	if err != nil {
		t.Fatalf("Screenshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("screenshot data is empty")
	}
}
