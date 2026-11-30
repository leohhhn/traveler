import {
  AttributionControl,
  LngLatBounds,
  Map as MapLibre,
  NavigationControl,
  Popup,
  setWorkerUrl,
  type ExpressionSpecification,
  type GeoJSONSource,
  type LngLat,
  type MapMouseEvent,
  type StyleSpecification,
} from "maplibre-gl";
import type { Feature, FeatureCollection } from "geojson";
import { getHTML, getJSON, send, StaleError, type MapState, type MarkResult, type Marker } from "./api";
import { attachSearch } from "./search";
import { report, toast } from "./toast";

const BASEMAP = "https://tiles.openfreemap.org/styles/positron";
const COLORS = { visited: "#1f9d63", planned: "#3b6fe0", wishlist: "#e89b17" };
const NEARBY_ZOOM = 3.5;

/** Picks a color by a status value, with a fallback for none. */
function byStatus(value: ExpressionSpecification, other: string): ExpressionSpecification {
  return ["match", value, "visited", COLORS.visited, "planned", COLORS.planned, "wishlist", COLORS.wishlist, other];
}

/** Uses the online basemap for detail, or a plain globe when it is unreachable. */
async function baseStyle(): Promise<{ style: StyleSpecification; offline: boolean }> {
  try {
    const res = await fetch(BASEMAP, { signal: AbortSignal.timeout(5000) });
    if (!res.ok) throw new Error(`basemap: ${res.status}`);
    return { style: (await res.json()) as StyleSpecification, offline: false };
  } catch (error) {
    console.warn(error);
    toast("Detailed map unavailable; showing country outlines only");
    return {
      offline: true,
      style: {
        version: 8,
        sources: {},
        layers: [{ id: "ocean", type: "background", paint: { "background-color": "#a9c9e8" } }],
      },
    };
  }
}

function points(markers: Marker[]): FeatureCollection {
  return {
    type: "FeatureCollection",
    features: markers.map(
      (m, rank): Feature => ({
        type: "Feature",
        geometry: { type: "Point", coordinates: [m.lng, m.lat] },
        properties: { ref: m.ref, name: m.name, status: m.status ?? "", rank },
      }),
    ),
  };
}

export async function startGlobe(container: HTMLElement): Promise<void> {
  setWorkerUrl("/static/dist/maplibre-gl-worker.mjs");
  const { style, offline } = await baseStyle();
  style.projection = { type: "globe" };

  const map = new MapLibre({
    container,
    style,
    center: [15, 30],
    zoom: 1.8,
    attributionControl: false,
  });
  map.addControl(
    new AttributionControl({
      compact: true,
      customAttribution: "Country shapes: Natural Earth · Cities: GeoNames (CC BY 4.0)",
    }),
    "bottom-right",
  );
  map.addControl(new NavigationControl({ visualizePitch: true }), "bottom-right");
  await new Promise<void>((resolve) => map.once("load", () => resolve()));

  // Keep the basemap's labels above the country colors.
  const labels = map.getStyle().layers.find((layer) => layer.type === "symbol")?.id;
  const empty: FeatureCollection = { type: "FeatureCollection", features: [] };

  map.addSource("countries", { type: "geojson", data: "/geo/countries.geojson", promoteId: "code" });
  if (offline) {
    map.addLayer({ id: "land", type: "fill", source: "countries", paint: { "fill-color": "#eef0ea" } });
  }
  const state: ExpressionSpecification = ["to-string", ["feature-state", "status"]];
  const hovered: ExpressionSpecification = ["boolean", ["feature-state", "hover"], false];
  map.addLayer(
    {
      id: "country-fill",
      type: "fill",
      source: "countries",
      paint: {
        "fill-color": byStatus(state, "#5b6b82"),
        "fill-opacity": ["case", ["!=", state, ""], ["case", hovered, 0.7, 0.5], hovered, 0.2, 0],
      },
    },
    labels,
  );
  map.addLayer(
    { id: "country-line", type: "line", source: "countries", paint: { "line-color": "#7b8798", "line-width": 0.6 } },
    labels,
  );

  map.addSource("nearby", { type: "geojson", data: empty });
  map.addLayer({
    id: "nearby",
    type: "circle",
    source: "nearby",
    minzoom: NEARBY_ZOOM,
    paint: { "circle-radius": 4, "circle-color": "#fff", "circle-stroke-color": "#4a5568", "circle-stroke-width": 1.5 },
  });
  map.addSource("trip", { type: "geojson", data: empty });
  map.addLayer({
    id: "trip",
    type: "circle",
    source: "trip",
    paint: { "circle-radius": 12, "circle-opacity": 0, "circle-stroke-color": "#c2255c", "circle-stroke-width": 3 },
  });
  map.addSource("cities", { type: "geojson", data: empty });
  map.addLayer({
    id: "cities",
    type: "circle",
    source: "cities",
    paint: {
      "circle-radius": ["interpolate", ["linear"], ["zoom"], 1, 3.5, 8, 7],
      "circle-color": byStatus(["get", "status"], "#4a5568"),
      "circle-stroke-color": "#fff",
      "circle-stroke-width": 1.5,
    },
  });

  let colored: string[] = [];
  let mapRequest = 0;
  const refresh = async () => {
    const id = ++mapRequest;
    const data = await getJSON<MapState>("/api/map");
    if (id !== mapRequest) return; // a later answer is on its way
    for (const code of colored) map.setFeatureState({ source: "countries", id: code }, { status: "" });
    colored = Object.keys(data.countries);
    for (const code of colored) {
      map.setFeatureState({ source: "countries", id: code }, { status: data.countries[code] });
    }
    map.getSource<GeoJSONSource>("cities")!.setData(points(data.cities));
  };

  let nearbyRequest = 0;
  const loadNearby = async () => {
    const id = ++nearbyRequest;
    if (map.getZoom() < NEARBY_ZOOM) return;
    const b = map.getBounds();
    const wrap = (lng: number) => ((((lng + 180) % 360) + 360) % 360) - 180;
    const whole = b.getEast() - b.getWest() >= 360;
    const box = [whole ? -180 : wrap(b.getWest()), b.getSouth(), whole ? 180 : wrap(b.getEast()), b.getNorth()];
    try {
      const found = await getJSON<Marker[]>(`/api/cities?bbox=${box.join(",")}`);
      if (id === nearbyRequest) map.getSource<GeoJSONSource>("nearby")!.setData(points(found));
    } catch (error) {
      report(error);
    }
  };
  map.on("moveend", () => void loadNearby());

  // Side panel.
  const panel = document.getElementById("panel")!;
  let panelRequest = 0;
  let panelClicked: LngLat | undefined; // where the shown panel was opened from
  let searchSaves = 0;
  const closePanel = () => {
    panelRequest++;
    panel.hidden = true;
    panel.replaceChildren();
  };
  /** Fetches a panel, again if marks were saved while it was on its way. */
  const fetchPanel = async (ref: string): Promise<string> => {
    let html: string;
    let version: number;
    do {
      version = searchSaves;
      html = await getHTML(`/panel?ref=${encodeURIComponent(ref)}`);
    } while (version !== searchSaves);
    return html;
  };
  const showPanel = (html: string, clicked?: LngLat): HTMLElement => {
    panelClicked = clicked;
    panel.innerHTML = html; // rendered and escaped by the server
    panel.hidden = false;
    const article = panel.querySelector("article")!;
    const form = article.querySelector<HTMLFormElement>(".add-town");
    if (form && clicked) {
      const at = clicked.wrap();
      form.hidden = false;
      form.addEventListener("submit", (event) => {
        event.preventDefault();
        const data = new FormData(form);
        const visited = data.get("mark") === "visited";
        void change({
          new: { name: data.get("name"), country_code: article.dataset.country, lat: at.lat, lng: at.lng },
          visited,
          wishlist: !visited,
        });
      });
    }
    return article;
  };
  /** Shows a place. `clicked` is where the user pointed, for adding a town. */
  const openPanel = async (ref: string, clicked?: LngLat): Promise<HTMLElement | null> => {
    const id = ++panelRequest;
    const html = await fetchPanel(ref);
    return id === panelRequest ? showPanel(html, clicked) : null;
  };
  /**
   * Brings an open panel up to date after a change made elsewhere. It does not
   * count as a new request, so a place being opened still appears and is flown to.
   */
  const updatePanel = async (result?: MarkResult) => {
    searchSaves++;
    const shown = panel.querySelector("article");
    if (!shown) return; // closed
    const gone = result?.removed && result.ref === shown.dataset.ref;
    const id = panelRequest;
    const country = `country:${gone ? result.country_code : shown.dataset.country}`;
    let replaced = !!gone;
    let html: string;
    try {
      html = await fetchPanel(gone ? country : shown.dataset.ref!);
    } catch (error) {
      if (!(error instanceof StaleError)) throw error;
      // The shown town's ref is from before an import: fall back to its country.
      report(error);
      replaced = true;
      html = await fetchPanel(country);
    }
    // Leave the panel alone if it was closed or shows something newer by now.
    if (id !== panelRequest || panel.querySelector("article") !== shown) return;
    const town = shown.querySelector<HTMLInputElement>(".add-town [name=name]")?.value;
    const mark = shown.querySelector<HTMLInputElement>(".add-town [name=mark]:checked")?.value;
    const scroll = panel.scrollTop;
    const article = showPanel(html, replaced ? undefined : panelClicked);
    if (town) article.querySelector<HTMLInputElement>(".add-town [name=name]")!.value = town;
    if (mark) article.querySelector<HTMLInputElement>(`.add-town [name=mark][value=${mark}]`)!.checked = true;
    panel.scrollTop = scroll;
  };

  const change = async (body: object) => {
    try {
      const result = await send<MarkResult>("POST", "/api/places/mark", body);
      await refresh();
      await openPanel(result.removed ? `country:${result.country_code}` : result.ref);
    } catch (error) {
      recover(error);
    }
  };

  /** Reports a failure. If the page was out of date, replaces whatever may hold old refs. */
  const recover = (error: unknown) => {
    report(error);
    if (!(error instanceof StaleError)) return;
    refreshSearch();
    Promise.all([refresh(), updatePanel()]).catch(report);
  };

  const focus = async (ref: string) => {
    const article = await openPanel(ref);
    if (!article || article.dataset.hasPoint !== "true") return;
    map.flyTo({
      center: [Number(article.dataset.lng), Number(article.dataset.lat)],
      zoom: article.dataset.kind === "city" ? 8 : Math.max(3.5, Math.min(map.getZoom(), 6)),
    });
  };

  panel.addEventListener("click", (event) => {
    const target = event.target as HTMLElement;
    if (target.closest(".close")) closePanel();
    const link = target.closest<HTMLElement>("[data-open]");
    if (link) {
      event.preventDefault();
      focus(link.dataset.open!).catch(recover);
    }
  });
  panel.addEventListener("change", (event) => {
    if (!(event.target as HTMLElement).closest(".marks")) return;
    const article = panel.querySelector("article")!;
    const checked = (name: string) => article.querySelector<HTMLInputElement>(`[name=${name}]`)!.checked;
    article.querySelector<HTMLFieldSetElement>(".marks")!.disabled = true;
    void change({ ref: article.dataset.ref, visited: checked("visited"), wishlist: checked("wishlist") });
  });

  // Pointing and clicking. Cities win over the country beneath them.
  const featureAt = (event: MapMouseEvent) => {
    const { x, y } = event.point;
    // Where dots overlap, prefer my own places, then the largest city (the
    // server lists nearby cities by population).
    const city = map
      .queryRenderedFeatures(
        [
          [x - 6, y - 6],
          [x + 6, y + 6],
        ],
        { layers: ["cities", "nearby"] },
      )
      .sort(
        (a, b) =>
          Number(a.layer.id === "nearby") - Number(b.layer.id === "nearby") || a.properties.rank - b.properties.rank,
      )[0];
    if (city) return { city: city.properties as { ref: string; name: string } };
    const country = map.queryRenderedFeatures(event.point, { layers: ["country-fill"] })[0];
    const properties = country?.properties as { code: string; name: string } | undefined;
    return properties?.code ? { country: properties } : {};
  };

  const tooltip = new Popup({ closeButton: false, closeOnClick: false, offset: 10 });
  let hover = "";
  const setHover = (code: string) => {
    if (hover) map.setFeatureState({ source: "countries", id: hover }, { hover: false });
    hover = code;
    if (hover) map.setFeatureState({ source: "countries", id: hover }, { hover: true });
  };
  map.on("mousemove", (event) => {
    const { city, country } = featureAt(event);
    setHover(country?.code ?? "");
    const name = city?.name ?? country?.name;
    map.getCanvas().style.cursor = name ? "pointer" : "";
    if (name) tooltip.setLngLat(event.lngLat).setText(name).addTo(map);
    else tooltip.remove();
  });
  map.on("mouseout", () => {
    setHover("");
    tooltip.remove();
  });
  map.on("click", (event) => {
    const { city, country } = featureAt(event);
    if (city) openPanel(city.ref).catch(recover);
    else if (country) openPanel(`country:${country.code}`, event.lngLat).catch(recover);
    else closePanel();
  });

  const refreshSearch = attachSearch(
    document.querySelector<HTMLElement>(".search-box")!,
    (m) => void focus(m.ref).catch(recover),
    async (result) => {
      await Promise.all([refresh(), updatePanel(result)]);
    },
  );

  await refresh();

  const params = new URLSearchParams(location.search);
  const ref = params.get("ref");
  const trip = params.get("trip");
  if (ref) {
    await focus(ref);
  } else if (trip) {
    const { title, places } = await getJSON<{ title: string; places: Marker[] }>(
      `/api/trips/${encodeURIComponent(trip)}`,
    );
    map.getSource<GeoJSONSource>("trip")!.setData(points(places));
    const bounds = new LngLatBounds();
    for (const p of places) bounds.extend([p.lng, p.lat]);
    if (!bounds.isEmpty()) map.fitBounds(bounds, { padding: 100, maxZoom: 7 });
    toast(`Showing: ${title}`);
  }
}
