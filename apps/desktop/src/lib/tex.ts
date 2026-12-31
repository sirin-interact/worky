// Draws formulas. What does it is large, so it comes with the first one.

type Katex = typeof import("katex").default;

let ready: Katex | undefined;
let coming: Promise<Katex> | undefined;
const load = () => coming ??= Promise.all([import("katex"), import("katex/dist/katex.min.css")]).then(([module]) => (ready = module.default)).catch((error) => {
  coming = undefined;
  throw error;
});

function draw(katex: Katex, element: HTMLElement, tex: string, displayMode: boolean): void {
  try {
    // Nothing in it may lead elsewhere, and none may be as large as it likes.
    katex.render(tex, element, { displayMode, output: "html", strict: false, trust: false, maxSize: 40, maxExpand: 500 });
    element.classList.remove("as-text");
  } catch {
    element.textContent = tex;
  }
}

/** Puts a formula into an element. Until it can be drawn, and when it has a mistake, its text is there. */
export function drawFormula(element: HTMLElement, tex: string, display: boolean): void {
  element.setAttribute("role", "math");
  element.setAttribute("aria-label", tex);
  element.classList.toggle("wide", display);
  element.classList.add("as-text");
  if (ready) return draw(ready, element, tex, display);
  element.textContent = tex;
  // The element can have another one by then.
  void load().then((katex) => { if (element.getAttribute("aria-label") === tex) draw(katex, element, tex, display); }).catch(() => {});
}

/** The same for all that are on a page made of HTML. See reader.ts. */
export function drawFormulas(root: ParentNode): void {
  for (const element of root.querySelectorAll<HTMLElement>(".tex[data-raw]")) {
    element.contentEditable = "false";
    drawFormula(element, element.textContent ?? "", element.hasAttribute("data-display"));
  }
}
