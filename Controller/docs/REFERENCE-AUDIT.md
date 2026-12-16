# pigo reference audit

Date: 2026-12-13

The authorized reference scope was limited to `D:\科研攻坚\AGENTNET源代码\third_party\pigo` and its applicable `AGENTS.md`. No unrelated source under the parent project was inspected.

The supplied pigo snapshot contains package sources and documentation but does not include a CLI entry point or a buildable `pigo` executable. The README describes the CLI invocation used by the Controller SDK, including prompt input and `stream-json` output. The SDK integration uses the existing GuestService authorization path and exposes start, status, cursor-based output reading, and cancellation.

The provider retry, cancellation/draining, and structured event behavior remain owned by the referenced pigo implementation. This change does not add a replacement model loop. The CLI binary has not yet been installed on either approved test VM, and its GuestService authorization and lifecycle have not passed end-to-end validation.

No model-provider credentials or endpoint configuration were found in the reviewed pigo snapshot. A real model response remains unverified until the provider configuration is supplied. The current outstanding checks are installation, GuestService authorization, output reading, cancellation, and recovery after guest restart on `HYP-TEST-GUST-LINUX` and `HYP-TEST-GUST-WIN`.
