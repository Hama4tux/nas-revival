package main

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"nas-revival/backend/internal/diskpower"
	"nas-revival/backend/internal/helper"
	"nas-revival/backend/internal/smart"
	"nas-revival/backend/internal/storage"
)

// helperDiskPower reads the power state through the helper (the web process has no
// access to the disks) and the stored settings from their file.
type helperDiskPower struct {
	c          *helper.Client
	configPath string
}

func (p helperDiskPower) Read(ctx context.Context, device string) diskpower.Live {
	l, err := p.c.DiskPowerState(ctx, device)
	if err != nil {
		slog.Warn("disk power state failed", "device", device, "err", err)
		return diskpower.Live{State: diskpower.StateUnknown, CheckedAt: time.Now()}
	}
	return l
}

func (p helperDiskPower) Config() (diskpower.Config, error) { return diskpower.Load(p.configPath) }

// diskHistorySampler gives the standby tracker one round of samples (PWR-04)
// and remembers which disks were present for the health warnings.
type diskHistorySampler struct {
	storage storage.Collector
	power   helperDiskPower
	smart   *smart.Service
	tracker *diskpower.Tracker

	mu    sync.Mutex
	names map[string]string // disk ID → kernel name, from the last round
}

func (s *diskHistorySampler) sample(ctx context.Context) []diskpower.Sample {
	rep, err := s.storage.Report()
	if err != nil {
		slog.Warn("disk power history: storage report failed", "err", err)
		return nil
	}
	now := s.tracker.Now()
	var smartRep *smart.Report
	out := []diskpower.Sample{}
	names := map[string]string{}
	for _, d := range rep.Disks {
		if !d.SMART {
			continue // USB bridges answer CHECK POWER MODE unreliably
		}
		names[d.ID] = d.Name
		smp := diskpower.Sample{ID: d.ID, Name: d.Name, System: d.System, State: s.power.Read(ctx, d.Name).State}
		if smp.State == diskpower.StateActive && s.tracker.CountersDue(d.ID, now) {
			if smartRep == nil {
				r := s.smart.Report(ctx)
				smartRep = &r
			}
			for _, sd := range smartRep.Disks {
				if sd.Name == d.Name && !sd.Standby {
					smp.LoadCycles, smp.StartStop = sd.LoadCycleCount, sd.StartStopCount
				}
			}
		}
		out = append(out, smp)
	}
	s.mu.Lock()
	s.names = names
	s.mu.Unlock()
	return out
}

func (s *diskHistorySampler) warnings() []diskpower.Warning {
	s.mu.Lock()
	names := s.names
	s.mu.Unlock()
	if names == nil {
		return nil
	}
	return s.tracker.Warnings(names)
}
