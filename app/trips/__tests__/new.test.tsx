import { describe, it, expect, vi, beforeEach } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { createElement, StrictMode } from "react";
import "@/lib/i18n";

const state = {
  params: {} as { destination?: string | string[]; template?: string },
};
const mockReplace = vi.fn();
const mockCreate = vi.fn();

vi.mock("expo-router", () => ({
  useLocalSearchParams: () => state.params,
  useRouter: () => ({ replace: mockReplace }),
}));
vi.mock("lucide-react-native", () => ({
  AlertCircle: () => null,
  ArrowRight: () => null,
  CheckCircle: () => null,
}));
vi.mock("@/lib/hooks/useTrips", () => ({
  useCreateTrip: () => ({ mutateAsync: mockCreate }),
}));
vi.mock("@/components/DatePicker", () => ({
  DatePicker: (props: {
    label: string;
    value: string;
    onChange: (v: string) => void;
  }) =>
    createElement("input", {
      "aria-label": props.label,
      value: props.value,
      onChange: (e: { target: { value: string } }) =>
        props.onChange(e.target.value),
    }),
}));

import NewTripScreen from "../new";

const name = () => screen.getByTestId("new-trip-title");
const button = () => screen.getByTestId("new-trip-create");
const type = (el: HTMLElement, value: string) =>
  fireEvent.change(el, { target: { value } });
const press = async () => {
  await act(async () => {
    fireEvent.click(button());
  });
};
const enter = async () => {
  await act(async () => {
    fireEvent.keyDown(name(), { key: "Enter" });
  });
};
const PARIS = {
  title: "Weekend in Paris",
  description:
    "A romantic getaway through the City of Light. Stroll along the Seine, explore charming neighborhoods, and savor world-class cuisine.",
};
const PARIS_PROMPT =
  "Plan a romantic weekend in Paris. I'd love to visit iconic landmarks, find cozy cafes, and experience the best of Parisian culture. Include restaurant recommendations and evening activities.";

beforeEach(() => {
  vi.clearAllMocks();
  state.params = {};
  mockCreate.mockResolvedValue({ id: "trip-9" });
});

describe("NewTripScreen", () => {
  it("is one form: a name, optional dates and notes, with nothing to create until there is a name", () => {
    render(createElement(NewTripScreen));
    expect(
      screen.getByRole("heading", { name: "Where to?" }),
    ).toBeInTheDocument();
    expect(name()).toHaveFocus();
    expect(screen.getByLabelText("Start date")).toHaveValue("");
    expect(screen.getByLabelText("End date")).toHaveValue("");
    expect(
      screen.getByText(
        "Leave the dates empty if they aren't settled. You can set them later in trip settings.",
      ),
    ).toBeInTheDocument();
    expect(screen.getByTestId("new-trip-description")).toHaveValue("");
    expect(button()).toHaveTextContent("Start planning");
    expect(button()).toBeDisabled();
    expect(mockCreate).not.toHaveBeenCalled();
  });

  it("starts from the destination it was opened with", () => {
    state.params = { destination: "Lisbon" };
    render(createElement(NewTripScreen));
    expect(name()).toHaveValue("Lisbon");
    expect(button()).not.toBeDisabled();
  });

  it("takes the first of a destination given twice, and no more of one than the server does", () => {
    state.params = { destination: ["Lisbon", "Porto"] };
    const { unmount } = render(createElement(NewTripScreen));
    expect(name()).toHaveValue("Lisbon");
    unmount();

    state.params = { destination: "x".repeat(511) + "🙂🙂" };
    render(createElement(NewTripScreen));
    expect(name()).toHaveValue("x".repeat(511) + "🙂");
  });

  it("stops the name and the notes at the lengths the server takes", () => {
    render(createElement(NewTripScreen));
    expect(name()).toHaveAttribute("maxlength", "512");
    expect(screen.getByTestId("new-trip-description")).toHaveAttribute(
      "maxlength",
      "5000",
    );
  });

  it("creates a trip from a name alone, with no dates made up, and opens its chat", async () => {
    render(createElement(NewTripScreen));
    type(name(), "  Lisbon  ");
    await press();
    expect(mockCreate).toHaveBeenCalledTimes(1);
    expect(mockCreate).toHaveBeenCalledWith({
      title: "Lisbon",
      description: undefined,
      startDate: undefined,
      endDate: undefined,
    });
    expect(mockReplace).toHaveBeenCalledWith({
      pathname: "/trips/trip-9/chat",
      params: {},
    });
  });

  it("sends the dates and notes that were given", async () => {
    render(createElement(NewTripScreen));
    type(name(), "Lisbon");
    type(screen.getByLabelText("Start date"), "2027-05-10");
    type(screen.getByLabelText("End date"), "2027-05-10");
    type(screen.getByTestId("new-trip-description"), "  Food and tiles  ");
    await press();
    expect(mockCreate).toHaveBeenCalledWith({
      title: "Lisbon",
      description: "Food and tiles",
      startDate: "2027-05-10",
      endDate: "2027-05-10",
    });
  });

  it("creates on Enter in the name, once however often it is pressed", async () => {
    mockCreate.mockReturnValue(new Promise(() => {}));
    render(createElement(NewTripScreen));
    type(name(), "Lisbon");
    await act(async () => {
      fireEvent.keyDown(name(), { key: "Enter" });
      fireEvent.keyDown(name(), { key: "Enter" });
    });
    await enter();
    expect(mockCreate).toHaveBeenCalledTimes(1);
  });

  it("does nothing on Enter with only spaces for a name", async () => {
    render(createElement(NewTripScreen));
    type(name(), "   ");
    expect(button()).toBeDisabled();
    await enter();
    expect(mockCreate).not.toHaveBeenCalled();
  });

  it("creates once when the button is pressed twice, and holds the form while it waits", async () => {
    mockCreate.mockReturnValue(new Promise(() => {}));
    render(createElement(NewTripScreen));
    type(name(), "Lisbon");
    await act(async () => {
      fireEvent.click(button());
      fireEvent.click(button());
    });
    expect(mockCreate).toHaveBeenCalledTimes(1);
    expect(button()).toBeDisabled();
    expect(button()).toHaveTextContent("Creating…");
    expect(name()).toHaveAttribute("readonly");
    expect(screen.getByTestId("new-trip-description")).toHaveAttribute(
      "readonly",
    );
  });

  it("stays held once the trip is made, while its chat opens", async () => {
    render(createElement(NewTripScreen));
    type(name(), "Lisbon");
    await press();
    await press();
    await enter();
    expect(mockCreate).toHaveBeenCalledTimes(1);
    expect(mockReplace).toHaveBeenCalledTimes(1);
  });

  it("refuses an end before the start, in place of the hint, until it is put right", async () => {
    render(createElement(NewTripScreen));
    type(name(), "Lisbon");
    type(screen.getByLabelText("Start date"), "2027-05-12");
    type(screen.getByLabelText("End date"), "2027-05-10");
    expect(screen.getByTestId("new-trip-date-error")).toHaveTextContent(
      "End date must be on or after start date",
    );
    expect(screen.queryByText(/Leave the dates empty/)).toBeNull();
    expect(button()).toBeDisabled();
    await enter();
    expect(mockCreate).not.toHaveBeenCalled();

    type(screen.getByLabelText("End date"), "");
    expect(screen.queryByTestId("new-trip-date-error")).toBeNull();
    await press();
    expect(mockCreate).toHaveBeenCalledWith(
      expect.objectContaining({ startDate: "2027-05-12", endDate: undefined }),
    );
  });

  it("waits, without an alert, while a date is half typed or has a year the server would refuse", async () => {
    render(createElement(NewTripScreen));
    type(name(), "Lisbon");
    type(screen.getByLabelText("Start date"), "2027-05-12");
    for (const [field, partial] of [
      ["End date", "0002-05-20"],
      ["End date", "0202-05-20"],
      ["End date", "20270-05-20"],
      ["Start date", "0202-05-12"],
    ] as const) {
      type(screen.getByLabelText("Start date"), "2027-05-12");
      type(screen.getByLabelText("End date"), "");
      type(screen.getByLabelText(field), partial);
      expect(screen.queryByTestId("new-trip-date-error")).toBeNull();
      expect(
        screen.getByText(
          "Finish each date, with a four-digit year, or clear it.",
        ),
      ).toBeInTheDocument();
      expect(button()).toBeDisabled();
    }
    await enter();
    expect(mockCreate).not.toHaveBeenCalled();

    type(screen.getByLabelText("Start date"), "1850-06-01");
    type(screen.getByLabelText("End date"), "2027-05-20");
    expect(screen.getByText(/Leave the dates empty/)).toBeInTheDocument();
    expect(button()).not.toBeDisabled();
  });

  it("does not offer a second trip when the first was made but its chat would not open", async () => {
    mockReplace.mockImplementationOnce(() => {
      throw new Error("navigation");
    });
    render(createElement(NewTripScreen));
    type(name(), "Lisbon");
    await press();
    expect(screen.queryByTestId("new-trip-error")).toBeNull();
    expect(button()).toBeDisabled();
    await press();
    expect(mockCreate).toHaveBeenCalledTimes(1);
  });

  it("says so in its own words when the trip cannot be created, and lets it be tried again", async () => {
    mockCreate.mockRejectedValueOnce(new Error("[internal] pq: relation"));
    render(createElement(NewTripScreen));
    type(name(), "Lisbon");
    await press();
    expect(screen.getByTestId("new-trip-error")).toHaveTextContent(
      "The trip couldn't be created. Please try again.",
    );
    expect(screen.queryByText(/pq: relation/)).toBeNull();
    expect(mockReplace).not.toHaveBeenCalled();
    expect(name()).toHaveValue("Lisbon");
    expect(button()).not.toBeDisabled();

    mockCreate.mockReturnValue(new Promise(() => {}));
    await press();
    expect(mockCreate).toHaveBeenCalledTimes(2);
    expect(screen.queryByTestId("new-trip-error")).toBeNull();
  });

  it("treats an answer with no trip in it as a failure", async () => {
    mockCreate.mockResolvedValueOnce(undefined);
    render(createElement(NewTripScreen));
    type(name(), "Lisbon");
    await press();
    expect(screen.getByTestId("new-trip-error")).toBeInTheDocument();
    expect(mockReplace).not.toHaveBeenCalled();
  });

  describe("from a template", () => {
    it("makes the trip on arrival, once, without dates, and opens its chat with the template's prompt", async () => {
      state.params = { template: "paris-weekend" };
      let made: (trip: { id: string }) => void = () => {};
      mockCreate.mockReturnValue(
        new Promise((resolve) => {
          made = resolve;
        }),
      );
      render(createElement(StrictMode, null, createElement(NewTripScreen)));
      expect(screen.getByTestId("new-trip-waiting")).toHaveTextContent(
        "Creating…",
      );
      expect(screen.queryByTestId("new-trip")).toBeNull();
      expect(mockCreate).toHaveBeenCalledTimes(1);
      expect(mockCreate).toHaveBeenCalledWith(PARIS);

      await act(async () => {
        made({ id: "trip-9" });
      });
      expect(mockReplace).toHaveBeenCalledTimes(1);
      expect(mockReplace).toHaveBeenCalledWith({
        pathname: "/trips/trip-9/chat",
        params: { suggestedPrompt: PARIS_PROMPT },
      });
    });

    it("never paints the form first", () => {
      state.params = { template: "paris-weekend" };
      // The create call goes out from the arrival effect, so what is on the
      // page when it is made is what the first paint showed.
      let formWasUp: boolean | undefined;
      mockCreate.mockImplementation(() => {
        formWasUp = !!screen.queryByTestId("new-trip-title");
        return new Promise(() => {});
      });
      render(createElement(NewTripScreen));
      expect(formWasUp).toBe(false);
    });

    it("falls back to the form, filled in from the template, when that fails", async () => {
      state.params = { template: "paris-weekend" };
      mockCreate.mockRejectedValueOnce(new Error("down"));
      await act(async () => {
        render(createElement(NewTripScreen));
      });
      expect(screen.getByText("Customized from template")).toBeInTheDocument();
      expect(screen.getByTestId("new-trip-error")).toBeInTheDocument();
      expect(name()).toHaveValue(PARIS.title);
      expect(screen.getByTestId("new-trip-description")).toHaveValue(
        PARIS.description,
      );

      type(name(), "Paris with the kids");
      await press();
      expect(mockCreate).toHaveBeenLastCalledWith({
        title: "Paris with the kids",
        description: PARIS.description,
        startDate: undefined,
        endDate: undefined,
      });
      expect(mockReplace).toHaveBeenCalledWith({
        pathname: "/trips/trip-9/chat",
        params: { suggestedPrompt: PARIS_PROMPT },
      });
    });

    it("is the plain form for a template it does not know", () => {
      state.params = { template: "atlantis" };
      render(createElement(NewTripScreen));
      expect(screen.queryByText("Customized from template")).toBeNull();
      expect(name()).toHaveValue("");
      expect(mockCreate).not.toHaveBeenCalled();
      expect(name()).not.toHaveAttribute("readonly");
      type(name(), "Atlantis");
      expect(button()).not.toBeDisabled();
    });
  });
});
