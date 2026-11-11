import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { moveIndex, typeAhead } from "./keyboard";
import { Switch } from "./switch";
import { RadioGroup } from "./radio-group";
import { Tooltip } from "./tooltip";
import { Alert } from "./alert";
import { Skeleton, SkeletonCard } from "./skeleton";
import { Field } from "./field";
import { Input } from "./input";
import { Form } from "./form";
import { DropdownMenu } from "./dropdown-menu";
import { Combobox, filterOptions } from "./combobox";
import { Stepper, stepStatuses } from "./stepper";
import { DateRangePicker, presetRange, rangeProblem, toLocalInput } from "./date-range-picker";

const noop = () => {};

describe("keyboard movement", () => {
  const all = [true, true, true];
  it("moves with the arrows and wraps", () => {
    expect(moveIndex("ArrowDown", 0, all)).toBe(1);
    expect(moveIndex("ArrowDown", 2, all)).toBe(0);
    expect(moveIndex("ArrowUp", 0, all)).toBe(2);
    expect(moveIndex("ArrowDown", -1, all)).toBe(0);
    expect(moveIndex("ArrowUp", -1, all)).toBe(2);
  });
  it("skips disabled items and goes to the ends with Home and End", () => {
    expect(moveIndex("ArrowDown", 0, [true, false, true])).toBe(2);
    expect(moveIndex("Home", 2, [false, true, true])).toBe(1);
    expect(moveIndex("End", 0, [true, true, false])).toBe(1);
  });
  it("respects the orientation and ignores other keys", () => {
    expect(moveIndex("ArrowRight", 0, all, "vertical")).toBeNull();
    expect(moveIndex("ArrowRight", 0, all, "horizontal")).toBe(1);
    expect(moveIndex("ArrowDown", 0, all, "horizontal")).toBeNull();
    expect(moveIndex("ArrowLeft", 0, all, "both")).toBe(2);
    expect(moveIndex("a", 0, all)).toBeNull();
  });
  it("does nothing when every item is disabled or the list is empty", () => {
    expect(moveIndex("ArrowDown", 0, [false, false])).toBeNull();
    expect(moveIndex("Home", 0, [])).toBeNull();
  });
  it("jumps to the next item starting with a typed letter", () => {
    const labels = ["Edit", "Delete", "Duplicate", "Export"];
    expect(typeAhead("d", 0, labels, [true, true, true, true])).toBe(1);
    expect(typeAhead("d", 1, labels, [true, true, true, true])).toBe(2);
    expect(typeAhead("D", 2, labels, [true, true, true, true])).toBe(1);
    expect(typeAhead("d", 0, labels, [true, false, true, true])).toBe(2);
    expect(typeAhead("z", 0, labels, [true, true, true, true])).toBeNull();
    expect(typeAhead("Enter", 0, labels, [true, true, true, true])).toBeNull();
  });
});

describe("Switch", () => {
  it("is a button with the switch role and its state", () => {
    const on = renderToStaticMarkup(<Switch checked onCheckedChange={noop} aria-label="Wi-Fi" />);
    expect(on).toContain('role="switch"');
    expect(on).toContain('aria-checked="true"');
    expect(on).toContain('type="button"');
    expect(on).toContain("bg-primary");
    const off = renderToStaticMarkup(<Switch checked={false} onCheckedChange={noop} disabled />);
    expect(off).toContain('aria-checked="false"');
    expect(off).toContain("disabled");
  });
});

describe("RadioGroup", () => {
  it("lets Tab reach only the chosen option", () => {
    const html = renderToStaticMarkup(<RadioGroup label="Plan" value="b" onValueChange={noop} options={[{ value: "a", label: "A" }, { value: "b", label: "B" }, { value: "c", label: "C", disabled: true }]} />);
    expect(html).toContain('role="radiogroup"');
    expect(html).toContain('aria-label="Plan"');
    expect(html.match(/role="radio"/g)).toHaveLength(3);
    expect(html.match(/tabindex="0"/g)).toHaveLength(1);
    expect(html).toMatch(/aria-checked="true" tabindex="0"[^>]*>.*B/);
  });
  it("falls back to the first enabled option when nothing valid is chosen", () => {
    const html = renderToStaticMarkup(<RadioGroup label="Plan" value={"x" as "a"} onValueChange={noop} options={[{ value: "a", label: "A", disabled: true }, { value: "b" as "a", label: "B" }]} />);
    expect(html).toMatch(/tabindex="-1".*tabindex="0"/);
  });
});

describe("Tooltip", () => {
  it("describes its element and starts hidden", () => {
    const html = renderToStaticMarkup(<Tooltip content="Restart the service"><button type="button" aria-describedby="other">R</button></Tooltip>);
    expect(html).toContain('role="tooltip"');
    expect(html).toContain("hidden");
    const id = /role="tooltip"[^>]*?|id="([^"]+)" role="tooltip"/.exec(html)?.[1];
    expect(id).toBeTruthy();
    expect(html).toContain(`aria-describedby="other ${id}"`);
  });
  it("renders the element alone when there is no text", () => {
    expect(renderToStaticMarkup(<Tooltip content=""><button type="button">R</button></Tooltip>)).toBe('<button type="button">R</button>');
  });
});

describe("Alert", () => {
  it("announces warnings and errors, and reads information politely", () => {
    expect(renderToStaticMarkup(<Alert tone="destructive" title="Failed" />)).toContain('role="alert"');
    expect(renderToStaticMarkup(<Alert tone="warning" title="Careful" />)).toContain('role="alert"');
    const info = renderToStaticMarkup(<Alert title="Note" action={<button type="button">Open</button>}>Body</Alert>);
    expect(info).toContain('role="status"');
    expect(info).toContain('data-tone="info"');
    expect(info).toContain("Body");
    expect(info).toContain("Open");
  });
});

describe("Skeleton", () => {
  it("is hidden from screen readers and sized by classes", () => {
    const html = renderToStaticMarkup(<Skeleton className="h-4 w-32" />);
    expect(html).toContain('aria-hidden="true"');
    expect(html).toContain("h-4 w-32");
    expect(renderToStaticMarkup(<SkeletonCard lines={2} />).match(/data-skeleton/g)).toHaveLength(3);
  });
});

describe("Field", () => {
  it("ties the label, hint and error to the control", () => {
    const html = renderToStaticMarkup(<Field label="Name" hint="Shown in lists" error="Required" required><Input /></Field>);
    const id = /<input[^>]*\sid="([^"]+)"/.exec(html)?.[1];
    expect(id).toBeTruthy();
    expect(html).toContain(`for="${id}"`);
    expect(html).toContain(`aria-describedby="${id}-hint ${id}-error"`);
    expect(html).toContain('aria-invalid="true"');
    expect(html).toContain('aria-required="true"');
    expect(html).toContain(`id="${id}-error"`);
  });
  it("keeps the control's own id and description", () => {
    const html = renderToStaticMarkup(<Field label="Port" optional="(optional)"><Input id="port" aria-describedby="note" /></Field>);
    expect(html).toContain('for="port"');
    expect(html).toContain('aria-describedby="note"');
    expect(html).toContain("(optional)");
    expect(html).not.toContain("aria-invalid");
  });
});

describe("Form", () => {
  it("renders the fields then the actions, main action last", () => {
    const html = renderToStaticMarkup(<Form onSubmit={noop} submitLabel="Save" cancel={<button type="button">Cancel</button>}><Input /></Form>);
    expect(html).toContain("<form");
    expect(html).toContain("novalidate");
    expect(html.indexOf("Cancel")).toBeLessThan(html.indexOf("Save"));
    expect(html).toContain('type="submit"');
  });
});

describe("DropdownMenu", () => {
  it("is a menu button that starts closed", () => {
    const html = renderToStaticMarkup(<DropdownMenu label="More" trigger="…" items={[{ label: "Edit" }, { separator: true }, { label: "Delete", destructive: true }]} />);
    expect(html).toContain('aria-haspopup="menu"');
    expect(html).toContain('aria-expanded="false"');
    expect(html).toContain('aria-label="More"');
    expect(html).not.toContain("Delete");
  });
});

describe("Combobox", () => {
  const options = [
    { value: "web-01", label: "web-01", description: "10.0.0.1 Ubuntu" },
    { value: "db-01", label: "db-01", description: "10.0.0.2 Rocky" },
    { value: "win", label: "Windows desk", description: "10.0.0.9" },
  ];
  it("filters by every word, in label, value or description", () => {
    expect(filterOptions(options, "").map((o) => o.value)).toEqual(["web-01", "db-01", "win"]);
    expect(filterOptions(options, "ubuntu").map((o) => o.value)).toEqual(["web-01"]);
    expect(filterOptions(options, "10.0 rocky").map((o) => o.value)).toEqual(["db-01"]);
    expect(filterOptions(options, "DESK").map((o) => o.value)).toEqual(["win"]);
    expect(filterOptions(options, "nothing")).toEqual([]);
  });
  it("shows the chosen option's label and starts closed", () => {
    const html = renderToStaticMarkup(<Combobox value="win" onValueChange={noop} options={options} aria-label="Host" />);
    expect(html).toContain('role="combobox"');
    expect(html).toContain('aria-expanded="false"');
    expect(html).toContain('value="Windows desk"');
    expect(html).not.toContain('role="listbox"');
  });
});

describe("Stepper", () => {
  it("derives statuses from the position unless given", () => {
    const steps = [{ id: "a", title: "A" }, { id: "b", title: "B", status: "error" as const }, { id: "c", title: "C" }, { id: "d", title: "D" }];
    expect(stepStatuses(steps, 2)).toEqual(["done", "error", "current", "todo"]);
  });
  it("marks the current step and offers finished steps as buttons", () => {
    const html = renderToStaticMarkup(<Stepper label="Setup" current={1} onStepClick={noop} steps={[{ id: "a", title: "Account" }, { id: "b", title: "Host" }, { id: "c", title: "Notify" }]} />);
    expect(html).toContain('aria-current="step"');
    expect(html.match(/<button/g)).toHaveLength(1);
    expect(html).toContain('data-status="todo"');
  });
});

describe("DateRangePicker", () => {
  it("formats local times for the inputs", () => {
    expect(toLocalInput(new Date(2026, 0, 5, 7, 3))).toBe("2026-01-05T07:03");
  });
  it("builds presets that end now", () => {
    const now = new Date(2026, 10, 12, 12, 0);
    expect(presetRange("24h", now)).toEqual({ from: "2026-11-11T12:00", to: "2026-11-12T12:00" });
    expect(presetRange("1h", now).from).toBe("2026-11-12T11:00");
  });
  it("explains why a range cannot be used", () => {
    expect(rangeProblem({ from: "", to: "2026-11-12T12:00" })).toBe("missing");
    expect(rangeProblem({ from: "2026-11-12T12:00", to: "2026-11-12T12:00" })).toBe("order");
    expect(rangeProblem({ from: "2026-11-01T00:00", to: "2026-11-12T00:00" }, 7)).toBe("too-long");
    expect(rangeProblem({ from: "2026-11-10T00:00", to: "2026-11-12T00:00" }, 7)).toBe("");
  });
  it("shows the problem next to the inputs", () => {
    const html = renderToStaticMarkup(<DateRangePicker value={{ from: "2026-11-12T12:00", to: "2026-11-11T12:00" }} onChange={noop} />);
    expect(html).toContain('type="datetime-local"');
    expect(html).toContain('aria-invalid="true"');
    expect(html.match(/<button/g)).toHaveLength(4);
  });
});
