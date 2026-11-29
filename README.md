# Travel Globe

A personal map of where I have been and where I want to go, shown on an explorable 3D globe. It runs on my laptop first and can be deployed to Vercel later.

> **Status:** planning. There is no code yet. This README is the build plan.

## Scope

**Version 1**

- A 3D globe: rotate, zoom, click a country or a city.
- **Places:** mark a country or city as **visited**, **want to go**, or both (for places I want to return to). No dates or trip needed.
- **Trips:** record a period of time, a description and the list of cities and countries visited. Everything in a trip shows up as visited across the app.
- Search cities and countries by name. Add a missing town by clicking the map.
- Lists of places and trips, and basic stats (countries and cities visited).
- Export and import all data as JSON.

**Later:** photos, syncing between laptop and deployed app, timeline view, share link.

**Not planned:** regions or areas within countries, multiple users, turn-by-turn maps, satellite imagery or 3D terrain.

## Technology

| Part | Choice | Why |
|---|---|---|
| Backend | Go, standard `net/http` | Built-in routing is enough for an app this size |
| HTML | Go's standard [`html/template`](https://pkg.go.dev/html/template) | Built in, escapes output automatically, no code generation |
| Frontend logic | TypeScript, no UI framework | The only complex part is the globe |
| Bundling | [esbuild](https://esbuild.github.io) through its Go API | One Go command builds the frontend; `tsc --noEmit` does type checks |
| Globe | [MapLibre GL JS](https://maplibre.org) with globe projection | Open source, no API key, zooms smoothly from planet to city |
| Country shapes | [Natural Earth](https://www.naturalearthdata.com) (public domain) | Clickable, colourable country polygons that work offline |
| Detailed basemap | [OpenFreeMap](https://openfreemap.org) | Free tiles without a key. Needs internet; no availability guarantee |
| City data | [GeoNames](https://www.geonames.org) `cities15000` (CC BY 4.0) | Cities above 15,000 people, plus capitals |
| Local database | SQLite via `modernc.org/sqlite` | One file, pure Go, no server |
| Hosted database | [Turso](https://turso.tech) (libSQL) | SQLite-compatible, so the same SQL should work. Free tier |
| Migrations | [goose](https://github.com/pressly/goose) | Plain SQL files |

## How it fits together

```
Browser                                   Go server
┌──────────────────────────────┐          ┌─────────────────────────────┐
│ server-rendered pages        │  HTML    │ handlers + html/template    │
│ TypeScript                   │ <──────> │ place and trip logic        │
│  ├ globe (MapLibre)          │  JSON    │ city search (in memory)     │
│  └ side panel and forms      │          │ store ──> SQLite or Turso   │
└──────────────┬───────────────┘          └─────────────────────────────┘
               └──> OpenFreeMap tiles
```

- Pages and side-panel fragments are rendered by `html/template`. TypeScript swaps them in and keeps the globe colours in step.
- Reference data (countries and cities) is read-only and ships inside the binary. The database holds only my own data, so it stays small and easy to move.
- Templates and static files are embedded with `go:embed`, so a release is a single binary.

## Data model

Places and trips are separate. A place is a country or city I care about. A trip is a period of time that refers to places.

```
places
  id
  kind            'country' | 'city'
  country_code    ISO 3166-1 alpha-2
  geonames_id     null for countries and hand-added towns
  name, lat, lng
  marked_visited  bool, set by hand
  wishlist        bool
  created_at, updated_at

trips
  id
  title
  start_date      'YYYY', 'YYYY-MM' or 'YYYY-MM-DD'
  end_date        same formats, optional
  description
  created_at, updated_at

trip_places
  trip_id         -> trips.id
  place_id        -> places.id
  position        order within the trip
```

### How trips and places stay in step

Visited status is **calculated from both sources, never copied**:

- A **city** is visited if it is marked by hand, or is in a trip that has started.
- A **country** is visited if it is marked by hand, is in a trip that has started, or has a visited city.

Example: a trip with Tokyo, Osaka and Kyoto shows all three cities and Japan as visited. Japan does not need to be added to the trip.

Because nothing is copied, edits stay correct on their own:

- Removing Kyoto from the trip removes its visited status, unless another trip or a hand mark still covers it.
- Deleting the trip does the same for all its places. Hand marks are never touched by trip changes.
- Unmarking a place that is also in a trip leaves it visited, and the side panel says which trips are the reason.

Other rules:

- A trip needs a title, a start date and at least one place.
- Adding a place to a trip creates the place if it is new. A place appears once per trip but in any number of trips.
- Dates can be partial, because old trips are often remembered only by year.
- A trip that starts in the future is **upcoming**. Its places are shown as planned and do not count as visited. A trip counts from the moment its start date, month or year begins.
- The wishlist is independent. A trip does not clear it.
- Each country and each GeoNames city exists at most once in `places`.
- Photos will later be a `photos` table linked to `trips`, with files on disk locally and object storage when deployed.

## Routes

| Route | Purpose |
|---|---|
| `GET /` | Globe page |
| `GET /places` | Places list and stats |
| `GET /trips`, `GET /trips/{id}` | Trip list, trip detail and form |
| `GET /panel/...` | Side-panel fragment for a country or city |
| `GET /api/map` | Visited, planned and wishlist state for colouring the globe |
| `GET /api/search?q=` | City and country search |
| `POST/PATCH/DELETE /api/places`, `/api/trips` | Changes |
| `GET /api/export`, `POST /api/import` | Backup and transfer |

## Project layout

```
cmd/server/main.go     start the server
tools/build/           esbuild
tools/geodata/         download and trim Natural Earth and GeoNames
internal/
  geo/                 reference data and search
  travel/              places, trips and visited rules
  store/               database access and migrations/
  web/                 handlers, middleware, templates/*.html
web/src/               TypeScript and CSS
web/static/            built assets and geodata (embedded)
data/                  local database (not committed)
```

## Build plan

Each phase ends with something that runs.

| Phase | Work | Done when |
|---|---|---|
| 0. Skeleton | Go module, server, one template page, esbuild pipeline, CI | `go run ./cmd/server` shows a page with working TypeScript |
| 1. Globe | MapLibre globe, country polygons, hover and click | Clicking any country shows its name in a side panel |
| 2. Marking | SQLite, migrations, visited and wishlist for countries, colouring | Marks survive a restart |
| 3. Cities | GeoNames import, search, city markers, hand-added towns | I can find a city, fly to it and mark it |
| 4. Trips | Trip form with city and country search, dates, trip list, calculated visited status | A trip with Tokyo, Osaka and Kyoto shows them and Japan as visited, and deleting it reverts only what it added |
| 5. Backup and stats | Stats, export and import | An export imported into an empty database gives the same data |
| 6. Deploy | Login, Turso, Vercel configuration | The deployed app requires a password and keeps data across deploys |
| 7. Photos | Upload, thumbnails, storage | Photos appear on a trip, locally and deployed |

### Testing

- Table-driven Go tests for date parsing, the visited rules (including trip edits, deletions and upcoming trips) and search.
- A test that renders every template, since `html/template` errors only appear at run time.
- Store tests against a real temporary SQLite database.
- HTTP tests for handlers, including authentication.
- A check that every country shape maps to a country code. Natural Earth's `ISO_A2` is `-99` for some countries, including France and Norway, so start from `ISO_A2_EH` and handle the leftovers explicitly.
- Manual checks of the globe until the UI settles.

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | `8080` | Listen port |
| `HOST` | `127.0.0.1` | Listen address; the Vercel setup must use `0.0.0.0` |
| `DATABASE_URL` | `file:data/travel.db` | SQLite file or Turso URL |
| `DATABASE_AUTH_TOKEN` | none | Turso token |
| `APP_PASSWORD` | none | Required when not listening on localhost |

## Security

- Locally the server listens only on `127.0.0.1`, needs no login, and rejects unexpected `Host` headers.
- On any other address it refuses to start without `APP_PASSWORD`.
- Login uses a signed, `HttpOnly`, `Secure` cookie and limits repeated attempts.
- Changing requests are protected against cross-site forgery.
- Descriptions are escaped on output. Map popups set text, never raw HTML.

## Deploying to Vercel

- Vercel's [Go runtime](https://vercel.com/docs/functions/runtimes/go) runs a normal Go server from `cmd/server/main.go` that listens on `PORT`. Set `"framework": "go"` in `vercel.json`. The runtime was in beta when this plan was written.
- Set `buildCommand` to run `tools/build` before `go build`.
- A local SQLite file will not persist there, which is why the deployed app uses Turso.
- Local and deployed data are separate. Use export and import to move it.

## Open points to check while building

- Local Go is 1.24.5; current goose and SQLite releases need Go 1.26 or newer. Upgrade before phase 0.
- Confirm Vercel supports the chosen Go version.
- Choose the Turso driver in phase 6 (`libsql-client-go` or the newer `tursogo`) and test it on Vercel. If neither works well, the alternative is Postgres (for example Neon), at the cost of a second SQL dialect.
- Decide how to count territories and disputed areas in the country total.
- Check how small countries look and click at the chosen Natural Earth resolution.

## Credits

The app must show attribution for OpenStreetMap, OpenMapTiles, OpenFreeMap and GeoNames.
