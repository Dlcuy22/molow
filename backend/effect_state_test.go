package backend

import (
	"testing"
	"time"

	"github.com/dlcuy22/molo"
)

func effectSession(t *testing.T) *PlayerService {
	t.Helper()
	p, err := molo.New(molo.WithBackend("fake"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	s := &PlayerService{player: p, closing: make(chan struct{}), state: loadSessionState(quietLog)}
	stopStateTimer(t, s)
	s.restoreEffects()
	return s
}

func TestImportedEffectsSaveWhileRunning(t *testing.T) {
	isolateConfig(t)
	s := effectSession(t)
	const preset = `{"output":{"plugins_order":["crossfeed"],"crossfeed":{"fcut":850,"feed":6.2,"bypass":true}}}`
	if _, err := s.ImportEasyEffectsPresetData(preset); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(loadSessionState(quietLog).Effects) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("import was not saved while running")
		}
		time.Sleep(20 * time.Millisecond)
	}
	got := effectSession(t).player.Pipeline().Post
	if len(got) != 1 || got[0].Kind != "crossfeed" || got[0].Params["bypass"] != true {
		t.Fatalf("restored import: %v", got)
	}
}

func TestRestoreSkipsMissingEffect(t *testing.T) {
	isolateConfig(t)
	state := defaultSessionState()
	state.Effects = []byte(`[
		{"ID":"first","Kind":"crossfeed"},
		{"ID":"missing","Kind":"script","Impl":"missing-script"},
		{"ID":"last","Kind":"crossfeed","Params":{"bypass":true}}
	]`)
	if err := saveSessionState(state); err != nil {
		t.Fatal(err)
	}
	got := effectSession(t).player.Pipeline().Post
	if len(got) != 2 || got[0].ID != "first" || got[1].ID != "last" || got[1].Params["bypass"] != true {
		t.Fatalf("restored stages: %v", got)
	}
}

func TestEffectEditsSurviveRestart(t *testing.T) {
	isolateConfig(t)
	s := effectSession(t)
	first, err := s.AddEffect("crossfeed", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AddEffect("equalizer", "equalizer-rbj")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.MoveEffect(second, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEffectParam(second, "band0-gain", 4.0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEffectBypass(first, true); err != nil {
		t.Fatal(err)
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	next := effectSession(t)
	stages := next.player.Effects().EffectChain().Stages
	if len(stages) != 2 || stages[0].ID != second || stages[1].ID != first ||
		stages[0].Values["band0-gain"] != 4.0 || stages[1].Values["bypass"] != true {
		t.Fatalf("restored chain: %+v", stages)
	}
	for _, id := range []string{first, second} {
		if err := next.RemoveEffect(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := next.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if got := effectSession(t).player.Pipeline().Post; len(got) != 0 {
		t.Fatalf("removed stages returned: %v", got)
	}
}

func TestAppliedPresetSelectionSurvivesRestart(t *testing.T) {
	isolateConfig(t)
	s := effectSession(t)
	id, err := s.AddEffect("equalizer", "equalizer-rbj")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyEffectPreset(id, presetSourceBuiltin, "Flat"); err != nil {
		t.Fatal(err)
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}

	next := effectSession(t)
	chain, err := next.EffectChain()
	if err != nil {
		t.Fatal(err)
	}
	var found *EffectStageInfo
	for i := range chain.Stages {
		if chain.Stages[i].ID == id {
			found = &chain.Stages[i]
		}
	}
	if found == nil {
		t.Fatalf("stage %s missing after restart: %+v", id, chain.Stages)
	}
	if found.PresetSource != presetSourceBuiltin || found.PresetName != "Flat" {
		t.Fatalf("restored selection = %q/%q, want builtin/Flat", found.PresetSource, found.PresetName)
	}
}
