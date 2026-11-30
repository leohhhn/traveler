CREATE TABLE places (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    kind           TEXT    NOT NULL CHECK (kind IN ('country', 'city')),
    country_code   TEXT    NOT NULL CHECK (length(country_code) = 2),
    geonames_id    INTEGER CHECK (geonames_id IS NULL OR kind = 'city'),
    name           TEXT    NOT NULL,
    lat            REAL    NOT NULL,
    lng            REAL    NOT NULL,
    marked_visited INTEGER NOT NULL DEFAULT 0 CHECK (marked_visited IN (0, 1)),
    wishlist       INTEGER NOT NULL DEFAULT 0 CHECK (wishlist IN (0, 1)),
    created_at     TEXT    NOT NULL,
    updated_at     TEXT    NOT NULL
);

CREATE UNIQUE INDEX places_country ON places (country_code) WHERE kind = 'country';
CREATE UNIQUE INDEX places_geonames ON places (geonames_id) WHERE geonames_id IS NOT NULL;

CREATE TABLE trips (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    title       TEXT NOT NULL,
    start_date  TEXT NOT NULL,
    end_date    TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL
);

CREATE TABLE trip_places (
    trip_id  INTEGER NOT NULL REFERENCES trips (id) ON DELETE CASCADE,
    place_id INTEGER NOT NULL REFERENCES places (id) ON DELETE RESTRICT,
    position INTEGER NOT NULL,
    PRIMARY KEY (trip_id, place_id)
);

CREATE INDEX trip_places_place ON trip_places (place_id);
