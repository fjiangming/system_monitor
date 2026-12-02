package main

import (
	"database/sql"
	"errors"
	"math"
	"strings"
)

type ResourcePeak struct {
	Percent     float64 `json:"percent"`
	Average     float64 `json:"average"`
	At          int64   `json:"at"`
	Cores       int     `json:"cores,omitempty"`
	MemoryUsed  uint64  `json:"memoryUsed,omitempty"`
	MemoryTotal uint64  `json:"memoryTotal,omitempty"`
}

type ResourcePeaks struct {
	Range           string        `json:"range"`
	From            int64         `json:"from"`
	To              int64         `json:"to"`
	FirstAt         int64         `json:"firstAt"`
	LastAt          int64         `json:"lastAt"`
	Samples         int           `json:"samples"`
	CPUSamples      int           `json:"cpuSamples"`
	MemorySamples   int           `json:"memorySamples"`
	RetentionDays   int           `json:"retentionDays"`
	MaxGapSeconds   int64         `json:"maxGapSeconds"`
	CapacityChanged bool          `json:"capacityChanged"`
	CPU             *ResourcePeak `json:"cpu"`
	Memory          *ResourcePeak `json:"memory"`
}

func resourceRangeSeconds(period string) int64 {
	switch period {
	case "24h":
		return 86400
	case "7d":
		return 7 * 86400
	case "30d":
		return 30 * 86400
	}
	return 0
}

func saveResourceHistory(tx *sql.Tx, sampleID int64, snapshot *Snapshot) error {
	cpuValid := snapshot.Cores > 0 && !math.IsNaN(snapshot.CPU) && !math.IsInf(snapshot.CPU, 0) && snapshot.CPU >= 0 && snapshot.CPU <= 100
	for _, message := range snapshot.Errors {
		if strings.Contains(message, "CPU 采集失败") {
			cpuValid = false
		}
	}
	memoryValid := snapshot.MemoryTotal > 0 && snapshot.MemoryTotal <= math.MaxInt64 && snapshot.MemoryUsed <= snapshot.MemoryTotal
	var used, total uint64
	if memoryValid {
		used, total = snapshot.MemoryUsed, snapshot.MemoryTotal
	}
	_, err := tx.Exec(`INSERT INTO resource_history(sample_id,cores,cpu_valid,memory_valid,memory_used,memory_total) VALUES(?,?,?,?,?,?)`, sampleID, max(0, snapshot.Cores), cpuValid, memoryValid, used, total)
	return err
}

const resourceHistorySource = ` FROM history h LEFT JOIN resource_history r ON r.sample_id=h.id WHERE h.server_id=? AND h.at>=? AND h.at<=?`
const validResourceCPU = `COALESCE(r.cpu_valid,1)=1 AND h.cpu BETWEEN 0 AND 100`
const validResourceMemory = `COALESCE(r.memory_valid,1)=1 AND h.memory BETWEEN 0 AND 100`

func (s *Store) ResourcePeaks(id, period string, now int64) (ResourcePeaks, error) {
	seconds := resourceRangeSeconds(period)
	result := ResourcePeaks{Range: period, From: now - seconds, To: now}
	if seconds == 0 {
		return result, errors.New("无效的统计范围")
	}
	var exists int
	if err := s.DB.QueryRow(`SELECT 1 FROM servers WHERE id=?`, id).Scan(&exists); err != nil {
		return result, err
	}
	config, _ := s.Config()
	result.RetentionDays = config.Storage.MetricsDays
	from := max(result.From, now-int64(result.RetentionDays)*86400)
	args := []any{id, from, now}
	tx, err := s.DB.Begin()
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var cpuAverage, memoryAverage float64
	var coreKinds, memoryKinds int
	err = tx.QueryRow(`SELECT COUNT(*),COALESCE(MIN(h.at),0),COALESCE(MAX(h.at),0),
COUNT(CASE WHEN `+validResourceCPU+` THEN 1 END),COUNT(CASE WHEN `+validResourceMemory+` THEN 1 END),
COALESCE(AVG(CASE WHEN `+validResourceCPU+` THEN h.cpu END),0),COALESCE(AVG(CASE WHEN `+validResourceMemory+` THEN h.memory END),0),
COUNT(DISTINCT CASE WHEN r.cpu_valid=1 THEN r.cores END),COUNT(DISTINCT CASE WHEN r.memory_valid=1 THEN r.memory_total END)`+resourceHistorySource, args...).Scan(
		&result.Samples, &result.FirstAt, &result.LastAt, &result.CPUSamples, &result.MemorySamples, &cpuAverage, &memoryAverage, &coreKinds, &memoryKinds)
	if err != nil {
		return result, err
	}
	result.CapacityChanged = coreKinds > 1 || memoryKinds > 1
	if result.CPUSamples > 0 {
		peak := &ResourcePeak{Average: cpuAverage}
		err = tx.QueryRow(`SELECT h.cpu,h.at,COALESCE(r.cores,0)`+resourceHistorySource+` AND `+validResourceCPU+` ORDER BY h.cpu DESC,h.at DESC,h.id DESC LIMIT 1`, args...).Scan(&peak.Percent, &peak.At, &peak.Cores)
		if err != nil {
			return result, err
		}
		result.CPU = peak
	}
	if result.MemorySamples > 0 {
		peak := &ResourcePeak{Average: memoryAverage}
		err = tx.QueryRow(`SELECT h.memory,h.at,COALESCE(r.memory_used,0),COALESCE(r.memory_total,0)`+resourceHistorySource+` AND `+validResourceMemory+` ORDER BY h.memory DESC,h.at DESC,h.id DESC LIMIT 1`, args...).Scan(&peak.Percent, &peak.At, &peak.MemoryUsed, &peak.MemoryTotal)
		if err != nil {
			return result, err
		}
		result.Memory = peak
	}
	// Include the unobserved edges of the requested window, not just internal gaps.
	result.MaxGapSeconds = now - result.From
	if result.Samples > 0 {
		err = tx.QueryRow(`SELECT COALESCE(MAX(at-previous),0) FROM (SELECT at,LAG(at) OVER (ORDER BY at,id) AS previous FROM history WHERE server_id=? AND at>=? AND at<=?)`, args...).Scan(&result.MaxGapSeconds)
		if err != nil {
			return result, err
		}
		result.MaxGapSeconds = max(result.MaxGapSeconds, result.FirstAt-result.From, now-result.LastAt)
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}
