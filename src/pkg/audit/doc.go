// Package audit implements the immutable, append-only, hash-chained audit
// ledger required by INV-06 for proposals, risk assessments, compliance
// decisions, executions, and post-rollback execution failures.
//
// Chain continuity across concurrent writers is serialized in PostgreSQL by
// locking the single-row audit_chain_head anchor via SELECT ... FOR UPDATE,
// preventing sequence gaps or hash forks under concurrent transactions.
package audit
