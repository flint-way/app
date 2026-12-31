package server

import (
	"testing"

	agent2 "github.com/flint-way/core/agent"
)

// 回退/重试定位全链路 0-based：历史条目 turnIndex 与 core
// RollbackToUserTurn 同口径，assistant 带 promptForRetry 供任意条重试。
func TestBuildChatEntriesTurnIndexZeroBased(t *testing.T) {
	entries := BuildChatEntries([]agent2.Message{
		{Role: "user", Message: "q1"},
		{Role: "assistant", Message: "a1"},
		{Role: "user", Message: "q2"},
		{Role: "assistant", Message: "a2"},
	})
	if len(entries) != 4 {
		t.Fatalf("entries=%d want 4", len(entries))
	}
	u0 := entries[0].Data.(UserMessageVM)
	a0 := entries[1].Data.(*AssistantTurnVM)
	u1 := entries[2].Data.(UserMessageVM)
	a1 := entries[3].Data.(*AssistantTurnVM)
	if u0.TurnIndex != 0 || u1.TurnIndex != 1 {
		t.Fatalf("user turnIndex %d,%d want 0,1", u0.TurnIndex, u1.TurnIndex)
	}
	if a0.TurnIndex != 0 || a0.PromptForRetry != "q1" {
		t.Fatalf("a0 turn=%d prompt=%q", a0.TurnIndex, a0.PromptForRetry)
	}
	if a1.TurnIndex != 1 || a1.PromptForRetry != "q2" {
		t.Fatalf("a1 turn=%d prompt=%q", a1.TurnIndex, a1.PromptForRetry)
	}
}
