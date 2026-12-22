import { describe, it, expect } from "vitest";
import { render, screen } from "@testing-library/react";
import { createElement } from "react";
import { Text, TextInput, fontFamilyFor } from "@/components/ui/Text";
import { fonts } from "@/lib/design";

describe("fontFamilyFor", () => {
  it("leaves the choice to the parent when the style sets neither weight nor family", () => {
    expect(fontFamilyFor(undefined)).toBeNull();
    expect(fontFamilyFor({ fontSize: 14 })).toBeNull();
  });

  it("picks the face that carries the weight", () => {
    expect(fontFamilyFor({ fontWeight: "400" })).toBe(fonts.body);
    expect(fontFamilyFor({ fontWeight: "500" })).toBe(fonts.bodyMedium);
    expect(fontFamilyFor({ fontWeight: "600" })).toBe(fonts.bodySemibold);
    expect(fontFamilyFor({ fontWeight: "700" })).toBe(fonts.bodyBold);
    expect(fontFamilyFor({ fontWeight: "bold" })).toBe(fonts.bodyBold);
    expect(fontFamilyFor({ fontWeight: 600 })).toBe(fonts.bodySemibold);
  });

  it("reads the last weight in a style array, as the platform would", () => {
    expect(
      fontFamilyFor([{ fontWeight: "700" }, false, [{ fontWeight: "500" }]]),
    ).toBe(fonts.bodyMedium);
  });

  it("keeps an explicit family and swaps system monospace for the mono face", () => {
    expect(
      fontFamilyFor({ fontFamily: fonts.display, fontWeight: "700" }),
    ).toBe(fonts.display);
    expect(fontFamilyFor({ fontFamily: "monospace" })).toBe(fonts.mono);
    expect(fontFamilyFor({ fontFamily: "Menlo" })).toBe(fonts.mono);
  });

  it("keeps a heavier weight when swapping system monospace", () => {
    expect(fontFamilyFor({ fontFamily: "monospace", fontWeight: "700" })).toBe(
      fonts.monoMedium,
    );
    expect(fontFamilyFor({ fontFamily: "monospace", fontWeight: "400" })).toBe(
      fonts.mono,
    );
  });

  it("uses the italic face for italic text, whatever its weight", () => {
    expect(fontFamilyFor({ fontStyle: "italic" })).toBe(fonts.bodyItalic);
    expect(fontFamilyFor({ fontStyle: "italic", fontWeight: "700" })).toBe(
      fonts.bodyItalic,
    );
  });
});

describe("Text", () => {
  it("sets the body face and drops the weight a single-weight face cannot honour", () => {
    render(createElement(Text, { style: { fontWeight: "600" } }, "Saved"));
    const el = screen.getByText("Saved");
    expect(el.style.fontFamily).toMatch(/^Inter_600SemiBold,/);
    expect(el.style.fontWeight).toBe("normal");
  });

  it("draws italic with the italic file and stops the platform slanting it again", () => {
    render(createElement(Text, { style: { fontStyle: "italic" } }, "Thinking"));
    const el = screen.getByText("Thinking");
    expect(el.style.fontFamily).toContain("Inter_400Regular_Italic");
    expect(el.style.fontStyle).toBe("normal");
  });

  it("never asks the platform to slant a loaded face, and leaves other families alone", () => {
    render(
      createElement(
        Text,
        { style: { fontFamily: fonts.display, fontStyle: "italic" } },
        "Heading",
      ),
    );
    expect(screen.getByText("Heading").style.fontStyle).toBe("normal");
    render(
      createElement(
        Text,
        {
          style: {
            fontFamily: "Georgia",
            fontStyle: "italic",
            fontWeight: "700",
          },
        },
        "Aside",
      ),
    );
    const aside = screen.getByText("Aside");
    expect(aside.style.fontStyle).toBe("italic");
    expect(aside.style.fontWeight).toBe("700");
  });

  it("names a fallback on the web so text never waits in the browser's default face", () => {
    render(createElement(Text, null, "Fallback"));
    expect(screen.getByText("Fallback").style.fontFamily).toMatch(
      /^Inter_400Regular,.+/,
    );
  });

  it("defaults to the regular body face", () => {
    render(createElement(Text, null, "Plain"));
    expect(screen.getByText("Plain").style.fontFamily).toMatch(
      /^Inter_400Regular,/,
    );
  });

  it("lets nested text with no weight of its own inherit its parent's face", () => {
    render(
      createElement(
        Text,
        { style: { fontWeight: "700" } },
        "Total ",
        createElement(Text, null, "inherits"),
        createElement(Text, { style: { fontWeight: "400" } }, "regular"),
      ),
    );
    expect(screen.getByText("inherits").style.fontFamily).toBe("");
    expect(screen.getByText("regular").style.fontFamily).toMatch(
      /^Inter_400Regular,/,
    );
  });
});

describe("TextInput", () => {
  it("types in the body face", () => {
    render(createElement(TextInput, { placeholder: "Where to?" }));
    expect(screen.getByPlaceholderText("Where to?").style.fontFamily).toMatch(
      /^Inter_400Regular,/,
    );
  });
});
