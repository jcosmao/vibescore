# Public read-only song sharing

A writer can publish a single song as a **public, read-only** link
(`/share/<token>`). The token is an unguessable capability (18 random bytes,
base64url) scoped to exactly one song. Anyone with the link can view the chart,
tab, and play it back; nobody can edit anything or reach any other song.

## How it works

- **Token**: stored per song (`songs.share_token`, nullable, unique). Created /
  rotated via `POST /api/songs/:id/share`, revoked via
  `DELETE /api/songs/:id/share` (both admin-only, behind the normal auth).
- **Public API** (no auth, token-scoped, read-only) under `/api/public`:
  - `GET /api/public/song/:token` — the song document (shared MIDI mix; private
    fields like the owner note and the token itself are stripped).
  - `GET /api/public/song/:token/tab` — tablature.
  - `GET /api/public/song/:token/midi` — the generated `.mid`. Generates it on
    demand (server default engine/humanizer) when it isn't on disk yet, then
    caches it — the `.mid` is a derived artifact, like the JSON cache, so this
    stays read-only with respect to the song. Creating the share pre-generates
    it in the background, so a visitor normally hits the cached file.
  - `GET /api/public/song/:token/backing/:tid/audio` — a backing stem, only if
    it belongs to that song **and is published**: a stem still in draft is
    absent from the shared song document and 404s here, so a share link never
    exposes a setup being worked on.
  - `GET /api/public/song/:token/videos/:vid/file` and
    `GET /api/public/song/:token/attachments/:aid/file` — a video memo or a
    linked file (PDF, photo), only if it belongs to that song.
  - `GET /api/public/soundfont` and `GET /api/public/soundfont/file/:name` — the
    global soundfont needed to render MIDI in the browser.
- **SPA route**: `/share/:token` renders the song read-only (the `SongSheet`
  `publicToken` prop disables every write — mix persistence, MIDI generation,
  soundfont switching, uploads, annotations, etc.).

## Trust model

The token **is** the authorization: possession of the link grants read-only
access to that one song. There is no per-visitor identity. Revoke (rotate or
delete) the token to invalidate every link that was handed out. Tokens are not
listed in any search/listing response, only returned to the writer who creates
them.

One caveat worth knowing: the MIDI endpoint above is the only public path that
can do real work — an uncached `.mid` spawns MuseScore (up to 90 s, CPU-heavy)
for an *unauthenticated* caller, and nothing here is rate-limited. The share
pre-generates on creation so this is normally a cold-start-only cost, but a
leaked link to a song whose `.mid` keeps getting evicted is a compute
amplifier. If that ever matters, rate-limit `/api/public` at the proxy or drop
the on-demand generation and serve 404 until a writer has generated the file.

## Infrastructure: allow the public paths through authelia

The app is fronted by Traefik with a `forwardauth-authelia` middleware on the
whole host, so by default **every** path requires login. The public-share paths
must bypass authelia. Add a higher-priority Traefik route (Host + PathPrefix)
that serves the public paths **without** the auth middleware. Allow exactly:

- `/api/public` — the read-only token API (above).
- `/share` — the SPA route (returns `index.html`).
- `/assets` — the compiled SPA bundle (non-secret JS/CSS) needed to boot the page.

Nothing else. The authenticated catch-all keeps protecting the rest of `/api`
and the app.

### Traefik IngressRoute patch (k8s)

In the deployment repo, change the vibescore `IngressRoute` from a single
host route to two routes — a public one (no middleware) and the authenticated
catch-all:

```yaml
spec:
  entryPoints:
    - websecure
  routes:
  # Public read-only share — bypasses authelia (anonymous). Higher priority so
  # it wins over the authenticated catch-all.
  - match: Host(`guitar.cosmao.info`) && (PathPrefix(`/api/public`) || PathPrefix(`/share`) || PathPrefix(`/assets`) || PathPrefix(`/icon-`) || PathPrefix(`/logo-`))
    kind: Rule
    priority: 100
    services:
    - name: vibescore
      port: 8080
  # Everything else is behind authelia.
  - match: Host(`guitar.cosmao.info`)
    kind: Rule
    priority: 10
    middlewares:
    - name: forwardauth-authelia
      namespace: kube-system
    services:
    - name: vibescore
      port: 8080
  tls:
    certResolver: letsencrypt
```

### If authelia owns the access rules instead

If you gate via authelia's own `access_control` rather than by omitting the
Traefik middleware, add a `bypass` policy for the same paths, before the
catch-all `one_factor`/`two_factor` rule for the host:

```yaml
access_control:
  rules:
    - domain: guitar.cosmao.info
      policy: bypass
      resources:
        - '^/api/public(/.*)?$'
        - '^/share(/.*)?$'
        - '^/assets(/.*)?$'
        - '^/(icon|logo)-[^/]*\.png$'
    - domain: guitar.cosmao.info
      policy: one_factor   # (your existing rule for the rest)
```

After applying, an anonymous request to `/share/<token>` and the `/api/public/*`
calls it makes must return 200 (not redirect to the authelia login).
