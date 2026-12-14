package updsig

// PublicKey: the public half of the update key (tools/release/sign keygen,
// 13 December 2026). The private half never leaves the maintainer's PC.
// make_release.py checks it is a real key and that every zip it signs
// checks against it.
const PublicKey = "zOV6dPJWfCxkRANkKN7RjUap50rnwvanRWzJtCkIlEo="

// TestPublicKey: the public half of the update-test key (sign keygen -test,
// 13 December 2026), for make_release.py --test-update's zips. The helper
// and the installer take a zip signed with it only in an update test
// (-updatetest), over the test statement; a normal update refuses it.
const TestPublicKey = "mBBdKmexp6/N1GxDY+qBhGB6rbzA8luIAlytcl2I3BI="
