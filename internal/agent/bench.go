package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/MauricioLeon54/aldaba/internal/shadow"
)

// applyBenchConfig stands in for the shadow on a desk kit. It never touches the LAN.
func (boxAgent *agent) applyBenchConfig(ctx context.Context) error {
	raw, err := os.ReadFile(boxAgent.env.BenchConfigPath)
	if err != nil {
		return err
	}
	var desired shadow.Desired
	if err := json.Unmarshal(raw, &desired); err != nil {
		return fmt.Errorf("bench config: %w", err)
	}
	desired.Lan = nil
	plan, err := boxAgent.planConfig(desired)
	if err != nil {
		return fmt.Errorf("bench config: %w", err)
	}
	boxAgent.activate(ctx, plan.config)
	return nil
}
