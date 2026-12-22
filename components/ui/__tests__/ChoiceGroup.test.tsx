import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { ChoiceGroup } from "@/components/ui/ChoiceGroup";

const options = [
  { value: "editor", label: "Editor" },
  { value: "viewer", label: "Viewer" },
] as const;

function group(props: Partial<Parameters<typeof ChoiceGroup>[0]> = {}) {
  return createElement(ChoiceGroup, {
    label: "What they can do",
    options,
    value: "editor",
    onChange: () => {},
    ...props,
  });
}

describe("ChoiceGroup", () => {
  it("is a named radio group that marks the chosen option", () => {
    render(group());
    expect(
      screen.getByRole("radiogroup", { name: "What they can do" }),
    ).toBeInTheDocument();
    expect(
      screen
        .getAllByRole("radio")
        .map((r) => [r.textContent, r.getAttribute("aria-checked")]),
    ).toEqual([
      ["Editor", "true"],
      ["Viewer", "false"],
    ]);
  });

  it("reports the option that is pressed", () => {
    const onChange = vi.fn();
    render(group({ onChange }));
    fireEvent.click(screen.getByRole("radio", { name: "Viewer" }));
    expect(onChange.mock.calls).toEqual([["viewer"]]);
  });

  it("ignores presses while disabled", () => {
    const onChange = vi.fn();
    render(group({ onChange, disabled: true }));
    fireEvent.click(screen.getByRole("radio", { name: "Viewer" }));
    expect(onChange).not.toHaveBeenCalled();
  });

  it("gives each option a testID from the group's and its value", () => {
    render(group({ testID: "invite-role" }));
    expect(screen.getByTestId("invite-role-viewer")).toHaveTextContent(
      "Viewer",
    );
  });

  it("hands an option's icon the colour of its label", () => {
    const icon = vi.fn((_colour: string) => null);
    render(
      group({
        options: [{ value: "editor", label: "Editor", icon }, options[1]],
      }),
    );
    const rgb = (hex: string) =>
      `rgb(${[1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)).join(", ")})`;
    expect(rgb(icon.mock.calls[0]![0])).toBe(
      screen.getByText("Editor").style.color,
    );
  });
});
