// Package simulation implements the TASK-010 50-client, 24-month (504-tick)
// multi-agent simulation coordinator, bounded per-client worker pool,
// TX-A/TX-B crash recovery, and INV-01 through INV-06 post-run verification.
//
// MarketAgent remains strictly owned by the single coordinator goroutine per tick
// (T-05F-F-01), while disjoint client accounts execute concurrently inside a
// tick barrier with per-client PostgreSQL serialization (ADR-015).
package simulation
