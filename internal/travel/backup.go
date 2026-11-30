package travel

import "slices"

// BackupVersion is the version of the export format.
const BackupVersion = 1

// MaxBackupBytes is the largest backup file that can be imported.
const MaxBackupBytes = 20 << 20

// Backup is the export and import file.
type Backup struct {
	Version int `json:"version"`
	Snapshot
}

// MaxID is the largest id an import keeps. The database counts up from the
// largest id it holds, so huge ones would leave it unable to add anything. The
// limit leaves that room and stays exact in JavaScript numbers.
const MaxID = 1 << 40

// renumber returns new ids 1, 2, ... in the same order as the old ones if any id
// is above MaxID, and nil otherwise. The ids must be unique.
func renumber(ids []int64) map[int64]int64 {
	if len(ids) == 0 || slices.Max(ids) <= MaxID {
		return nil
	}
	slices.Sort(ids)
	out := make(map[int64]int64, len(ids))
	for i, id := range ids {
		out[id] = int64(i + 1)
	}
	return out
}

// boundIDs renumbers the places or trips of a validated backup if needed.
func (b *Backup) boundIDs() {
	var places, trips []int64
	for _, p := range b.Places {
		places = append(places, p.ID)
	}
	for _, t := range b.Trips {
		trips = append(trips, t.ID)
	}
	if ids := renumber(places); ids != nil {
		for i := range b.Places {
			b.Places[i].ID = ids[b.Places[i].ID]
		}
		for _, t := range b.Trips {
			for i, id := range t.PlaceIDs {
				t.PlaceIDs[i] = ids[id]
			}
		}
	}
	if ids := renumber(trips); ids != nil {
		for i := range b.Trips {
			b.Trips[i].ID = ids[b.Trips[i].ID]
		}
	}
}

// Validate checks an imported file and tidies it: names are trimmed, and ids
// above MaxID are renumbered. knownCountry reports whether a country code exists
// in the reference data.
func (b *Backup) Validate(knownCountry func(string) bool) error {
	if b.Version != BackupVersion {
		return Invalidf("unsupported backup version %d", b.Version)
	}
	// A file without these lists is not a backup, and importing it would erase
	// everything.
	if b.Places == nil || b.Trips == nil {
		return Invalidf("the file needs both a places and a trips list")
	}
	places := map[int64]bool{}
	countries, cities := map[string]bool{}, map[int64]bool{}
	for i := range b.Places {
		p := &b.Places[i]
		name, err := ValidateName(p.Name)
		switch {
		case err != nil:
			return Invalidf("place %d has no usable name", p.ID)
		case p.ID <= 0 || places[p.ID]:
			return Invalidf("place ids must be positive and unique (%d)", p.ID)
		case p.Kind != KindCountry && p.Kind != KindCity:
			return Invalidf("place %d has unknown kind %q", p.ID, p.Kind)
		case !knownCountry(p.CountryCode):
			return Invalidf("place %d has unknown country %q", p.ID, p.CountryCode)
		case !ValidCoordinates(p.Lat, p.Lng):
			return Invalidf("place %d has coordinates off the globe", p.ID)
		case p.GeonamesID < 0 || (p.Kind == KindCountry && p.GeonamesID != 0):
			return Invalidf("place %d has a bad GeoNames id", p.ID)
		case p.Kind == KindCountry && countries[p.CountryCode]:
			return Invalidf("country %s appears twice", p.CountryCode)
		case p.GeonamesID != 0 && cities[p.GeonamesID]:
			return Invalidf("city %d appears twice", p.GeonamesID)
		}
		p.Name = name
		places[p.ID] = true
		if p.Kind == KindCountry {
			countries[p.CountryCode] = true
		}
		cities[p.GeonamesID] = p.GeonamesID != 0
	}
	trips := map[int64]bool{}
	for i := range b.Trips {
		t := &b.Trips[i]
		if t.ID <= 0 || trips[t.ID] {
			return Invalidf("trip ids must be positive and unique (%d)", t.ID)
		}
		trips[t.ID] = true
		if err := t.Validate(len(t.PlaceIDs)); err != nil {
			return Invalidf("trip %d: %v", t.ID, err)
		}
		inTrip := map[int64]bool{}
		for _, id := range t.PlaceIDs {
			if !places[id] || inTrip[id] {
				return Invalidf("trip %d lists place %d twice or it does not exist", t.ID, id)
			}
			inTrip[id] = true
		}
	}
	b.boundIDs()
	return nil
}
