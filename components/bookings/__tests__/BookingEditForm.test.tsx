import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import "@/lib/i18n";
import { BookingSchema, BookingType } from "@gen/toqui/v1/booking_pb";

const update = { mutate: vi.fn(), isPending: false };
vi.mock("@/lib/hooks/useBookings", () => ({ useUpdateBooking: () => update }));
vi.mock("lucide-react-native", () => ({
  AlertCircle: () => null,
  CheckCircle: () => null,
}));

import { BookingEditForm } from "../BookingEditForm";

const tour = {
  id: "b-1",
  type: BookingType.TOUR,
  title: "Reef tour",
  confirmationCode: "T1",
  address: "Pier 4",
  priceCents: 8000n,
  currency: "USD",
  localStart: "2027-03-14T09:00",
  localEnd: "2027-03-14T12:00",
  timesEditable: true,
};
const onDone = vi.fn();
const open = (init: MessageInitShape<typeof BookingSchema> = {}) =>
  render(
    createElement(BookingEditForm, {
      tripId: "t1",
      booking: create(BookingSchema, { ...tour, ...init }),
      onDone,
    }),
  );
const type = (testID: string, value: string) =>
  fireEvent.change(screen.getByTestId(testID), { target: { value } });
const pick = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });
const save = () => fireEvent.click(screen.getByTestId("edit-save"));
const sent = () => {
  const [{ id, tripId, ...fields }] = update.mutate.mock.calls[0]!;
  expect([id, tripId]).toEqual(["b-1", "t1"]);
  return Object.fromEntries(
    Object.entries(fields as Record<string, unknown>).filter(([, value]) =>
      Array.isArray(value) ? value.length > 0 : !!value,
    ),
  );
};

beforeEach(() => {
  vi.clearAllMocks();
  update.isPending = false;
});

describe("BookingEditForm", () => {
  it("sends nothing when nothing was changed", () => {
    open();
    save();
    expect(update.mutate).not.toHaveBeenCalled();
    expect(onDone).toHaveBeenCalled();
  });

  it("sends only what was changed, as later mails leave that alone", () => {
    open();
    type("edit-title", " Snorkelling ");
    save();
    expect(sent()).toEqual({ title: "Snorkelling" });
  });

  it("sends only the time that was changed, as a mail may have moved the other", () => {
    open();
    type("edit-start-time", "10:30");
    save();
    expect(sent()).toEqual({ localStart: "2027-03-14T10:30" });
  });

  it("removes the end", () => {
    open();
    fireEvent.click(screen.getByTestId("edit-remove-end"));
    save();
    expect(sent()).toEqual({ clear: ["end_time"] });
  });

  it("empties an address that only the details have", () => {
    open({
      type: BookingType.HOTEL,
      address: "",
      bookingDetails: { case: "hotelDetails", value: { address: "Calle 5" } },
    });
    expect(screen.getByTestId("edit-address")).toHaveValue("Calle 5");
    type("edit-address", "");
    save();
    expect(sent()).toEqual({ clear: ["address"] });
  });

  it("empties what was emptied", () => {
    open();
    type("edit-code", "");
    type("edit-address", " ");
    type("edit-price", "");
    pick("Ends", "");
    type("edit-end-time", "");
    save();
    expect(sent()).toEqual({
      clear: ["confirmation_code", "address", "end_time", "price"],
    });
  });

  it("sends a price with its currency", () => {
    open();
    type("edit-price", "1,234.50");
    type("edit-currency", "cad");
    save();
    expect(sent()).toEqual({ priceCents: 123450n, currency: "CAD" });
  });

  it.each([
    ["edit-end-time", "08:00", "It can't end before it starts."],
    ["edit-title", "", "Give the booking a name."],
    ["edit-price", "a lot", "Write the price as a number"],
    ["edit-currency", "$", "Write the price as a number"],
  ])("will not save %s as %j", (field, value, says) => {
    open();
    type(field, value);
    expect(screen.getByTestId("edit-problem")).toHaveTextContent(says);
    expect(screen.getByTestId("edit-save")).toBeDisabled();
  });

  it("wants a day for a time", () => {
    open({ localEnd: "" });
    type("edit-end-time", "12:00");
    expect(screen.getByTestId("edit-problem")).toHaveTextContent(
      "Pick a date, too.",
    );
  });

  it("lets a ride arrive by a clock behind the one it left by", () => {
    open({ type: BookingType.TRAIN });
    type("edit-end-time", "08:50");
    expect(screen.queryByTestId("edit-problem")).toBeNull();
  });

  it("does not offer the times of a flight, and says where they come from", () => {
    open({ type: BookingType.FLIGHT, timesEditable: false });
    expect(screen.queryByTestId("edit-start-time")).toBeNull();
    expect(screen.getByText(/add the newer email/)).toBeInTheDocument();
  });

  it("says that a newer email is no way to change a flight that was changed by hand", () => {
    open({
      type: BookingType.FLIGHT,
      timesEditable: false,
      closedToMails: true,
    });
    expect(
      screen.getByText(/delete it and add the newer email/),
    ).toBeInTheDocument();
  });

  it("keeps what was typed when saving fails, and says so", () => {
    open();
    type("edit-title", "Snorkelling");
    save();
    const { onError, onSuccess } = update.mutate.mock.calls[0]![1];
    expect(onSuccess).toBe(onDone);
    fireEvent.focus(screen.getByTestId("edit-title"));
    onError(new ConnectError("gone", Code.NotFound));
    return screen.findByText("This booking has been deleted.").then(() => {
      expect(screen.getByTestId("edit-title")).toHaveValue("Snorkelling");
      expect(onDone).not.toHaveBeenCalled();
    });
  });
});
