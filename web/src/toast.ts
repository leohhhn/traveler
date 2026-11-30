let timer: number | undefined;

export function toast(message: string): void {
  const el = document.getElementById("toast");
  if (!el) return;
  el.textContent = message;
  el.hidden = false;
  clearTimeout(timer);
  timer = window.setTimeout(() => (el.hidden = true), 5000);
}

export function report(error: unknown): void {
  console.error(error);
  toast(error instanceof Error ? error.message : "Something went wrong");
}
