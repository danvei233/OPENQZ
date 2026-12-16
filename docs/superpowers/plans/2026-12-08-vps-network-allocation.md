# VPS Network Allocation Implementation Plan

> **For agentic workers:** Use `superpowers:test-driven-development` throughout. The implementation steps below track the backend work.

**Goal:** Allocate the primary and management IPv4 addresses from the stock used by the old QZ provisioning workflow.

**Architecture:** The administrator can preview inventory for a node. Provisioning independently rechecks inventory and atomically persists its addresses, claims, VM, and task before dispatch through the existing node adapter.

**Tech stack:** Go, Gin, GORM, local SQLite fixtures.

- [ ] Add an integration regression for the candidate and creation endpoints, the node payload, and a stale selected public address.
- [ ] Add transaction coverage for NAT, concurrent allocation, and callback release; preserve the manual compatibility entry.
- [ ] Implement candidate selection and allocation using the chosen node, typed stock, and existing claim lifecycle.
- [ ] Run the focused tests and backend suite against synthetic data.
