import { getJSON, send, type MarkResult, type Marker, type SearchResult } from "./api";
import { report, toast } from "./toast";

const MARKS = [
  ["visited", "Visited"],
  ["wishlist", "Want to go"],
] as const;
type Mark = (typeof MARKS)[number][0];
/** The marks set by hand. The server requires both in every change. */
type Flags = Record<Mark, boolean>;

interface Row {
  result: SearchResult;
  item: HTMLLIElement;
  toggles?: Record<Mark, HTMLButtonElement>;
  note?: HTMLElement;
}

const handMarks = (m: SearchResult): Flags => ({ visited: m.marked_visited, wishlist: m.wishlist });

/**
 * Wires a search input to its result list. With `marked`, every result also
 * gets toggles that save its marks at once; `marked` runs after saving.
 * Returns a function that fetches the results again, for when they are out of date.
 */
export function attachSearch(
  box: HTMLElement,
  pick: (m: Marker) => void,
  marked?: (result?: MarkResult) => Promise<void>,
): () => void {
  const input = box.querySelector("input")!;
  const list = box.querySelector<HTMLUListElement>(".results")!;
  let latest = 0;
  let timer: number | undefined;
  let results: SearchResult[] = [];
  const rows = new Map<string, Row>(); // the rows on screen, by ref
  const unsaved = new Map<string, Flags>(); // marks chosen but not yet saved
  let saves = 0; // answers fetched before the latest save are out of date

  const close = () => {
    latest++; // discard answers still on their way
    clearTimeout(timer);
    results = [];
    rows.clear();
    list.hidden = true;
    list.replaceChildren();
  };

  const choose = (m: Marker) => {
    close();
    input.value = "";
    pick(m);
  };

  /** Shows a row's marks: the chosen ones while saving, else the saved ones. */
  const paint = ({ result, item, toggles, note }: Row) => {
    if (!toggles || !note) return;
    const pending = unsaved.get(result.ref);
    const flags = pending ?? handMarks(result);
    for (const [mark] of MARKS) toggles[mark].setAttribute("aria-pressed", String(flags[mark]));
    item.setAttribute("aria-busy", String(!!pending));
    // The calculated status is only current once nothing is waiting to be saved.
    if (!pending) note.hidden = !(result.status === "visited" && !flags.visited);
    else if (flags.visited) note.hidden = true;
  };

  /** Saves a row's chosen marks, one request at a time for each place. */
  const save = async ({ ref, name }: Marker) => {
    let result: MarkResult | undefined;
    try {
      for (let flags = unsaved.get(ref)!; ; flags = unsaved.get(ref)!) {
        result = await send<MarkResult>("POST", "/api/places/mark", { ref, ...flags });
        saves++;
        const row = rows.get(ref);
        if (row) Object.assign(row.result, { marked_visited: flags.visited, wishlist: flags.wishlist });
        if (result.removed) toast(`Removed ${name}: an added town needs a mark or a trip`);
        if (result.removed || unsaved.get(ref) === flags) break; // else changed meanwhile
      }
      unsaved.delete(ref);
    } catch (error) {
      saves++; // the change may have reached the server all the same
      unsaved.delete(ref);
      const row = rows.get(ref);
      if (row) paint(row);
      report(error);
    }
    if (!list.hidden) void run();
    await marked!(result).catch(report);
  };

  const createRow = (result: SearchResult): Row => {
    const button = document.createElement("button");
    button.type = "button";
    const detail = document.createElement("small");
    detail.textContent = result.detail ?? "";
    button.append(result.name, " ", detail);
    const item = document.createElement("li");
    item.append(button);
    const row: Row = { result, item };
    button.addEventListener("click", () => choose(row.result));
    if (!marked) return row;

    item.className = "labelled";
    button.className = "pick";
    const note = document.createElement("small");
    note.className = "reason";
    note.id = `${input.id}-${result.ref}-reason`;
    note.textContent = `Counts as visited because of ${
      result.ref.startsWith("country:") ? "a trip or a visited city" : "a trip"
    }.`;
    note.hidden = true;
    const toggle = (mark: Mark, label: string) => {
      const b = document.createElement("button");
      b.type = "button";
      b.className = mark;
      b.textContent = label;
      b.setAttribute("aria-label", `${label}: ${result.name}`);
      b.addEventListener("click", (event) => {
        if (event.detail > 1) return; // the rest of a double click
        const { ref } = row.result;
        const saving = unsaved.has(ref);
        const flags = unsaved.get(ref) ?? handMarks(row.result);
        unsaved.set(ref, { ...flags, [mark]: !flags[mark] });
        paint(row);
        if (!saving) void save(row.result);
      });
      b.addEventListener("keydown", (event) => {
        if (event.key === "Enter" && event.repeat) event.preventDefault(); // a held key toggles once
      });
      return b;
    };
    row.toggles = { visited: toggle(...MARKS[0]), wishlist: toggle(...MARKS[1]) };
    row.toggles.visited.setAttribute("aria-describedby", note.id);
    row.note = note;
    const group = document.createElement("span");
    group.className = "toggles";
    group.append(row.toggles.visited, row.toggles.wishlist);
    item.append(group, note);
    return row;
  };

  /** Updates the list in place, so that buttons keep their focus and clicks. */
  const render = (found: SearchResult[]) => {
    const focused = document.activeElement as HTMLElement;
    const focusedItem = list.contains(focused) ? focused.closest("li") : null;
    const focusedIndex = focusedItem ? [...list.children].indexOf(focusedItem) : -1;
    const buttons = [...(focusedItem?.querySelectorAll("button") ?? [])];
    const focusedControl = buttons.indexOf(focused as HTMLButtonElement);

    results = found;
    const next = found.map((result) => {
      const row = rows.get(result.ref) ?? createRow(result);
      row.result = result;
      paint(row);
      return row;
    });
    rows.clear();
    for (const row of next) rows.set(row.result.ref, row);
    const items = next.map((row) => row.item);
    if (!items.length) {
      const item = document.createElement("li");
      item.className = "none";
      item.textContent = "No matches";
      items.push(item);
    }
    for (const child of [...list.children]) if (!items.includes(child as HTMLLIElement)) child.remove();
    items.forEach((item, i) => {
      if (list.children[i] !== item) list.insertBefore(item, list.children[i] ?? null);
    });
    list.hidden = false;

    // Moving or removing the focused button drops the focus: put it back, or on
    // the row that took its place.
    if (focusedIndex < 0 || document.activeElement === focused) return;
    if (focused.isConnected) return focused.focus();
    const neighbour = items[Math.min(focusedIndex, items.length - 1)].querySelectorAll("button")[focusedControl];
    (neighbour ?? input).focus();
  };

  const run = async () => {
    const id = ++latest;
    const q = input.value.trim();
    if (!q) return close();
    try {
      let found: SearchResult[];
      let version: number;
      do {
        version = saves;
        found = await getJSON<SearchResult[]>(`/api/search?q=${encodeURIComponent(q)}`);
        if (id !== latest) return;
      } while (version !== saves);
      render(found);
    } catch (error) {
      report(error);
    }
  };

  input.addEventListener("input", () => {
    results = [];
    clearTimeout(timer);
    timer = window.setTimeout(run, 150);
  });
  input.addEventListener("keydown", (event) => {
    if (event.key === "Escape") close();
    if (event.key === "Enter") {
      event.preventDefault(); // do not submit the surrounding form
      if (results[0]) choose(results[0]);
    }
  });
  if (marked) {
    list.addEventListener("keydown", (event) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      close();
      input.focus();
    });
  }
  document.addEventListener("click", (event) => {
    // The path is fixed when the click happens, even if the list changes since.
    if (!event.composedPath().includes(box)) close();
  });
  return () => {
    saves++; // answers on their way are out of date too
    if (!list.hidden) void run();
  };
}
