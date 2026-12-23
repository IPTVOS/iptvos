// Package chaos holds the stream engine's chaos tests (#32): real agent and
// worker processes against synthetic sources, broken on purpose while a
// viewer plays (source loss, worker crash, agent kill, agent upgrade). They
// run in CI on Linux without Docker; a red run blocks a release. The
// in-process ones that need the agent's internals (Main away and back, disk
// full for recording) are in internal/engine/agent (chaos_test.go).
package chaos
