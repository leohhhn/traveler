export interface Marker {
  ref: string;
  name: string;
  detail?: string;
  lat: number;
  lng: number;
  status?: string;
}

/** A search result, with the marks set by hand. `status` is calculated. */
export interface SearchResult extends Marker {
  marked_visited: boolean;
  wishlist: boolean;
}

/** The answer to a change of marks. `removed` means an added town was deleted. */
export interface MarkResult {
  ref: string;
  removed: boolean;
  country_code: string;
}

/** The answer to a saved trip. A later change of it must send the revision. */
export interface TripSaved {
  id: number;
  revision: string;
}

/** The answer to an import. `backup` is the server's copy of the replaced data, if there was any. */
export interface ImportResult {
  places: number;
  trips: number;
  backup?: string;
}

export interface MapState {
  countries: Record<string, string>;
  cities: Marker[];
}

/** The change was based on data that has since changed (status 409). */
export class StaleError extends Error {}

// For the 409 answers that are an HTML page, not JSON, such as /panel's.
const STALE = "the data changed after this page was loaded; reload the page and try again";

async function check(res: Response): Promise<Response> {
  if (res.ok) return res;
  const body = (await res.json().catch(() => null)) as { error?: string } | null;
  if (res.status === 409) throw new StaleError(body?.error ?? STALE);
  throw new Error(body?.error ?? `Request failed (${res.status})`);
}

export async function getJSON<T>(url: string): Promise<T> {
  return (await check(await fetch(url))).json() as Promise<T>;
}

export async function getHTML(url: string): Promise<string> {
  return (await check(await fetch(url))).text();
}

/** Sends a change. The server requires the JSON content type, even without a body. */
export async function send<T>(method: string, url: string, body?: unknown): Promise<T> {
  const res = await fetch(url, {
    method,
    headers: { "Content-Type": "application/json" },
    body: typeof body === "string" || body === undefined ? body : JSON.stringify(body),
  });
  return (await check(res)).json() as Promise<T>;
}
