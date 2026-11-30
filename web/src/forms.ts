import { send, type ImportResult, type TripSaved } from "./api";
import { attachSearch } from "./search";
import { report } from "./toast";

export function startTripForm(form: HTMLFormElement): void {
  const list = form.querySelector<HTMLOListElement>("#trip-places")!;
  const refs = () => [...list.querySelectorAll<HTMLElement>("li")].map((li) => li.dataset.ref!);

  attachSearch(form.querySelector<HTMLElement>(".search-box")!, (m) => {
    if (refs().includes(m.ref)) return;
    const item = document.createElement("li");
    item.dataset.ref = m.ref;
    const label = document.createElement("span");
    const detail = document.createElement("small");
    detail.textContent = m.detail ?? "";
    label.append(m.name, " ", detail);
    const remove = document.createElement("button");
    remove.type = "button";
    remove.textContent = "Remove";
    remove.setAttribute("aria-label", `Remove ${m.name}`);
    item.append(label, remove);
    list.append(item);
  });

  list.addEventListener("click", (event) => {
    const button = (event.target as HTMLElement).closest("button");
    button?.closest("li")?.remove();
  });

  form.addEventListener("submit", async (event) => {
    event.preventDefault();
    const data = new FormData(form);
    const id = form.dataset.id !== "0" ? form.dataset.id : "";
    const submit = form.querySelector<HTMLButtonElement>("[type=submit]")!;
    submit.disabled = true;
    try {
      const saved = await send<TripSaved>(id ? "PUT" : "POST", id ? `/api/trips/${id}` : "/api/trips", {
        title: data.get("title"),
        start_date: data.get("start_date"),
        end_date: data.get("end_date"),
        description: data.get("description"),
        places: refs(),
        revision: form.dataset.revision, // ignored for a new trip
      });
      location.assign(`/trips/${saved.id}`);
    } catch (error) {
      report(error);
      submit.disabled = false;
    }
  });
}

export function startDelete(button: HTMLButtonElement): void {
  button.addEventListener("click", async () => {
    if (!confirm("Delete this trip? Places you marked by hand are kept.")) return;
    try {
      const revision = encodeURIComponent(button.dataset.revision!);
      await send("DELETE", `/api/trips/${button.dataset.id}?revision=${revision}`);
      location.assign("/trips");
    } catch (error) {
      report(error);
    }
  });
}

// The last import's answer, kept for this tab so that it outlives the reload.
const IMPORTED = "traveler.imported";

const count = (n: number, noun: string) => `${n} ${noun}${n === 1 ? "" : "s"}`;

/** The kept answer, if there is one. Browsers that block storage throw instead. */
function keptImport(): ImportResult | undefined {
  try {
    return (JSON.parse(sessionStorage.getItem(IMPORTED) ?? "null") as ImportResult | null) ?? undefined;
  } catch (error) {
    console.warn(error);
    return undefined;
  }
}

/** Says what an import did and where the replaced data is, until dismissed. */
function showImported(heading: Element, { places, trips, backup }: ImportResult): void {
  document.querySelector(".imported")?.remove();
  const notice = document.createElement("div");
  notice.className = "imported";
  notice.setAttribute("role", "status");
  const text = document.createElement("p");
  text.textContent = `Imported ${count(places, "place")} and ${count(trips, "trip")}.`;
  notice.append(text);
  if (backup) {
    const saved = document.createElement("p");
    const path = document.createElement("code");
    path.textContent = backup;
    saved.append("The data it replaced is saved in ", path, ". Import that file to undo.");
    notice.append(saved);
  }
  const dismiss = document.createElement("button");
  dismiss.type = "button";
  dismiss.textContent = "Dismiss";
  dismiss.addEventListener("click", () => {
    notice.remove();
    try {
      sessionStorage.removeItem(IMPORTED);
    } catch (error) {
      console.warn(error); // blocked storage kept nothing
    }
  });
  notice.append(dismiss);
  heading.after(notice);
  notice.scrollIntoView({ block: "nearest" });
}

export function startImport(input: HTMLInputElement): void {
  const heading = input.closest("section")!.querySelector("h1")!;
  const kept = keptImport();
  if (kept) showImported(heading, kept);
  input.addEventListener("change", async () => {
    const file = input.files?.[0];
    if (!file) return;
    if (confirm(`Replace ALL places and trips with the contents of ${file.name}?`)) {
      try {
        const result = await send<ImportResult>("POST", "/api/import", await file.text());
        try {
          sessionStorage.setItem(IMPORTED, JSON.stringify(result));
          history.scrollRestoration = "manual"; // start at the top, where the notice is
          location.reload();
        } catch (error) {
          console.warn(error);
          showImported(heading, result); // no reload: it would lose the path
        }
      } catch (error) {
        report(error);
      }
    }
    input.value = "";
  });
}
