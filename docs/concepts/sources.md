# Sources

A **source** is a system that sends customer data to CDD for an organization: a CRM pushing updates over a
webhook, or one of the organization's web or mobile apps. Registering a source gives it **API keys** to identify
itself, and **permissions** that say which profile attributes it may write.

> API keys are issued and stored, but CDD does not check them on incoming data yet. The Sources API is the
> management side; using the keys and permissions on profile writes comes later.

---

## Types

Every source has a `type`, fixed when it is created:

| Type | What it is |
|---|---|
| `WEBHOOK` | A system that pushes data over HTTP, such as a CRM |
| `APPLICATION` | A web or mobile app of the organization |

`GET /templates/sources` returns these types, each with a display name and a description, for a console to offer
when an admin adds a source.

The identity provider is not a source: it already sends its users to CDD through its own sync endpoints.

## Fields

| Field | Rules |
|---|---|
| `name` | Required. 1–255 characters, spaces around it trimmed. Unique among the organization's sources that are not deleted, case-sensitive: `Mobile App` and `mobile app` are two names. A taken name is a 409 (`CDS-18007`) |
| `description` | Required. 1–1024 characters, spaces around it trimmed |
| `icon_url` | Optional. An absolute `https` URL of at most 2048 characters. `null` on PATCH removes it |
| `permissions` | Optional on create. See [Permissions](#permissions) |

`source_id`, `type` and `created_at` never change. `updated_at` changes with the source's fields and permissions,
not with its keys.

## Endpoints

All paths are under `/t/{org_handle}/cds/api/v1`.

| Method and path | What it does | Scope |
|---|---|---|
| `POST /sources` | Create a source and its first API key | `source:create` |
| `GET /sources` | List the sources, newest first | `source:view` |
| `GET /sources/{sourceId}` | Read a source with its permissions | `source:view` |
| `PATCH /sources/{sourceId}` | Change the name, description, icon or the whole permission list | `source:update` |
| `DELETE /sources/{sourceId}` | Delete a source and its keys and permissions (see [Deleting a source](#deleting-a-source)) | `source:delete` |
| `POST /sources/rotate-key?source_id=` | Create a new API key | `source:update` |
| `GET /sources/rotate-key?source_id=` | List the API keys, without their values | `source:view` |
| `DELETE /sources/rotate-key/{keyId}` | Delete an API key | `source:update` |
| `GET /sources/{sourceId}/permissions` | Read the permissions | `source:view` |
| `PUT /sources/{sourceId}/permissions` | Replace all the permissions | `source:update` |
| `PATCH /sources/{sourceId}/permissions` | Add and remove attributes, leaving the others | `source:update` |
| `GET /templates/sources` | List the source types, for a console | `source:view` |

In a child organization, a request needs the `org:` form of the scope: `org:source:view` to read. Child
organizations have no write scopes for sources (see [Child organizations](#child-organizations)).

A request body is at most 1 MiB; a larger one is a 400 (`CDS-18001`).

## Deleting a source

A delete removes the source's API keys, so they stop working at once, and its permissions. The source itself is
kept as **deleted**: it is no longer returned by any call, cannot be changed, and its name can be used by a new
source. Deleting it again, or deleting a source that does not exist, is a 204. The profiles it wrote are not
changed.

---

## API keys

- **Shown once.** A key's value (`key_value`) is in the response that creates it — `POST /sources` or
  `POST /sources/rotate-key` — and nowhere else. CDD stores only its SHA-256 hash, so a lost key cannot be
  recovered; create a new one instead.
- **Two at most, one at least.** A source can have at most two keys (409 `CDS-18027`), and its last key cannot be
  deleted (409 `CDS-18028`).
- **Latest.** In a key list the newest key is first and has `latest: true`.

**Rotating a key:**

1. `POST /sources/rotate-key?source_id=<id>` — the new key is returned with its value. The old key still works.
2. Move the client to the new key.
3. `DELETE /sources/rotate-key/<old keyId>` — the new key is now the only one, and the latest.

Parallel key changes on one source are safe: each locks the source first, so they run one after another and the
two-key and one-key rules always hold.

---

## Permissions

A permission names one **top-level** attribute of the profile schema that the source may write: add, change or
remove. Being listed is the permission; there is no `read` or `write`, because a source only writes.

```json
{
  "permissions": [
    { "attribute": "traits.loyalty_tier" },
    { "attribute": "traits.preferred_language" },
    { "attribute": "application_data.mobile_app.theme" }
  ]
}
```

- **Paths.** `traits.<name>` or `application_data.<application_identifier>.<name>`. A complex attribute such as
  `traits.address` covers its sub-attributes.
- **Deny by default.** An attribute not listed cannot be written.
- **Checked against the schema.** The attribute must exist in the organization's profile schema (its own,
  inherited or shared attributes). Otherwise the request is a 400 (`CDS-18004`) that names the attribute.
- **What a source cannot write.** Identity attributes (`identity_attributes.<name>`), which the identity provider
  manages, and `readOnly` attributes cannot be listed: a 400 (`CDS-18004`). A `writeOnly` attribute can.
- **Once.** An attribute listed twice is a 400 (`CDS-18004`).
- **Sorted.** Responses list the permissions sorted by `attribute`.
- **Schema changes.** A permission is stored against the schema attribute's ID, not its path, and is read with
  the attribute as it is now:
  - after a rename (or a new application identifier), it is returned with the new path;
  - after a change to `readOnly`, it is left out, because the source can no longer write the attribute; it is
    back if the attribute is made writable again;
  - an attribute renamed to a path a permission cannot be on (a sub-attribute, or a name of another scope) has
    its permission left out.

  These changes come from the schema, so they do not change the source's `updated_at`.
- **Schema deletes.** Deleting a schema attribute also removes every permission on it.

**Changing permissions:**

| Call | What it does |
|---|---|
| `POST /sources`, `PATCH /sources/{sourceId}`, `PUT .../permissions` | The list replaces the stored one; `[]` removes every permission |
| `PATCH .../permissions` | Adds the attributes in `add` and removes those in `remove`; the others stay |

A permissions patch looks like this:

```json
{
  "add": [{ "attribute": "application_data.mobile_app.theme" }],
  "remove": [{ "attribute": "traits.preferred_language" }]
}
```

Send at least one of `add` and `remove`, and neither empty or `null` (400 `CDS-18001`). An attribute may appear
only once across both lists. Adding an attribute the source already has, or removing one it does not have, is not
an error. A `remove` entry only needs a valid path, so a permission can be removed even after a schema change.

`POST /sources` and `PATCH /sources/{sourceId}` store the permissions in the same transaction as the source:
if a permission is refused, nothing is stored.

---

## Child organizations

A child organization can read only its own sources; a parent's sources are not visible to it. It cannot create,
change or delete sources, keys or permissions: those calls are a 403 (`CDS-17013`).

## Audit

Every write is recorded in the audit log: `source.create`, `source.update`, `source.delete`,
`source_api_key.create`, `source_api_key.delete` and `source_permission.update`. Key values and hashes are never
logged. See [Logging](../guides/logging.md).

## Errors

| Code | Status | When |
|---|---|---|
| `CDS-18001` | 400 | The body is invalid: malformed, an unknown field, a broken field rule, or over 1 MiB |
| `CDS-18002` | 400 | The `sourceId` is not a UUID |
| `CDS-18003` | 400 | The `keyId` is not a UUID |
| `CDS-18004` | 400 | A permission breaks a rule |
| `CDS-18006` | 404 | The organization has no source with this ID |
| `CDS-18007` | 409 | The organization already has a source with this name |
| `CDS-18027` | 409 | The source already has two API keys |
| `CDS-18028` | 409 | The API key is the source's only key |
| `CDS-18029` | 404 | The organization has no API key with this ID |
| `CDS-15701`–`CDS-15707` | 500 | The database failed |
