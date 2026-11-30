# Migrating to v0.12

v0.12 contains breaking changes. goflux is pre-1.0, so they ship in a minor release.

## `Message` JSON key `nats` renamed to `subject`

`Message.Subject` was serialized under the misnamed key `"nats"`. It is now `"subject"`. Transports send only the payload, so this only affects code that stores or sends whole `Message` values as JSON.

Decoding still accepts the old `"nats"` key, so stored messages load unchanged. Older versions cannot read the new `"subject"` key, so upgrade readers before writers.
