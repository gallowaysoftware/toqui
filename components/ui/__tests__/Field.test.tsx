import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent } from "@testing-library/react";
import { createElement } from "react";
import { Field } from "../Field";

describe("Field", () => {
  it("names its input by the label and passes typing on", () => {
    const onChangeText = vi.fn();
    render(
      createElement(Field, {
        label: "Email",
        value: "",
        onChangeText,
        placeholder: "you@example.com",
      }),
    );
    const input = screen.getByLabelText("Email");
    expect(input).toHaveAttribute("placeholder", "you@example.com");
    fireEvent.change(input, { target: { value: "a@b.co" } });
    expect(onChangeText).toHaveBeenCalledWith("a@b.co");
  });

  it("lets a caller restyle the input, as an error border does", () => {
    render(
      createElement(Field, {
        label: "Server address",
        style: { borderColor: "rgb(200, 0, 0)" },
      }),
    );
    expect(screen.getByLabelText("Server address")).toHaveStyle({
      borderColor: "rgb(200, 0, 0)",
    });
  });

  it("shows a hint only when given one", () => {
    const { rerender } = render(createElement(Field, { label: "Password" }));
    expect(screen.queryByText("At least 12 characters")).toBeNull();
    rerender(
      createElement(Field, {
        label: "Password",
        hint: "At least 12 characters",
      }),
    );
    expect(screen.getByText("At least 12 characters")).toBeInTheDocument();
  });
});
