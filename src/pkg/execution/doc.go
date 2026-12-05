// Package execution implements the atomic, fail-closed, idempotent trade execution
// engine required by INV-01 through INV-06.
//
// Every settled execution requires a valid APPROVED compliance.ComplianceDecision
// whose HMAC-SHA256 ApprovalToken is re-verified inside the same PostgreSQL
// transaction against live locked portfolio rows (SELECT ... FOR UPDATE).
//
// Global lock ordering DAG to prevent deadlocks:
//  1. portfolios row FOR UPDATE (per client)
//  2. trade_proposals / compliance_decisions / executions / positions mutations
//  3. audit_chain_head FOR UPDATE via audit.Recorder.RecordExecutionInTx
//
// Standalone audit calls outside execution only acquire lock (3). Rejected,
// failed, or mid-transaction rolled-back attempts never mutate financial tables
// and persist an EXECUTION_FAILURE audit record in a separate transaction after
// financial rollback completes.
package execution
