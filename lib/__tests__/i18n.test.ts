import { describe, it, expect, beforeAll } from "vitest";
import i18n from "i18next";
import { initReactI18next } from "react-i18next";
import en from "@/messages/en.json";

/**
 * Initialize i18next in the same way the app does (lib/i18n.tsx).
 * Because init() is synchronous when resources are provided inline,
 * i18n.isInitialized should be true immediately after this call.
 */
beforeAll(() => {
  if (!i18n.isInitialized) {
    i18n.use(initReactI18next).init({
      resources: { en: { translation: en } },
      lng: "en",
      fallbackLng: "en",
      interpolation: { escapeValue: false },
    });
  }
});

// ---------------------------------------------------------------------------
// Every t() key actually used across the codebase, extracted by grepping
// all files that call useTranslation() + t("...").
//
// If a key is added in a component but missing from en.json, this test
// will fail — catching the "untranslated string" bug at CI time.
// ---------------------------------------------------------------------------
const KEYS_USED_IN_APP: string[] = [
  // app/(tabs)/index.tsx
  "common.appName",
  "common.tagline",
  "common.signInWithEmail",
  "common.createAccount",
  "common.retry",
  "home.signInNote",
  "home.welcomeTitle",
  "home.welcomeSubtitle",
  "nav.trips",
  "nav.newTrip",
  "trips.loadError",
  "trips.loadErrorSubtitle",
  "trips.templates.title",
  "trips.templates.subtitle",

  // components/trips
  "tripsHome.underWay",
  "tripsHome.dateRange",
  "tripsHome.noDates",
  "tripsHome.openTrip",
  "tripsHome.openTripNamed",
  "tripsHome.planOpenDays",
  "tripsHome.openOfTotal",
  "tripsHome.daysOpen",
  "tripsHome.nothingBooked",
  "tripsHome.whereNext",
  "tripsHome.wherePlaceholder",
  "tripsHome.startPlanning",
  "tripsHome.routeLabel",
  // app/trips/[tripId]/index.tsx and its components
  "tripPage.back",
  "tripPage.dayOf",
  "tripPage.planInChat",
  "tripPage.addBooking",
  "tripPage.sections",
  "tripPage.tabs.itinerary",
  "tripPage.tabs.bookings",
  "tripPage.tabs.map",
  "tripPage.manageBookings",
  "tripPage.bookingsUnavailable",
  "tripPage.seeAllBookings",
  "tripPage.mapEmpty",
  "tripPage.openMap",
  "tripPage.mapLabel_one",
  "tripPage.mapLabel_other",
  "tripPage.placesOnMap_one",
  "tripPage.placesOnMap_other",
  "tripPage.ask.title",
  "tripPage.ask.openDays_one",
  "tripPage.ask.openDays_other",
  "tripPage.ask.knows",
  "tripPage.ask.ideasFor",
  "tripPage.ask.missing",
  "tripPage.ask.button",
  "tripPage.route",
  "tripPage.via",
  "tripPage.dayByDay",
  "tripPage.dayNumber",
  "tripPage.dayNumbers",
  "tripPage.travelDay",
  "tripPage.nothingPlanned",
  "tripPage.askForIdeas",
  "tripPage.askForIdeasFor",
  "tripPage.ideasPromptDay",
  "tripPage.ideasPromptDays",
  "tripPage.unscheduled",
  "tripPage.planUnavailable",
  "tripDetail.bookings",
  "tripDetail.settings",
  "tripDetail.loadError",
  "tripDetail.loadErrorSubtitle",
  "tripDetail.emptyState.headline",
  "tripDetail.emptyState.subtitle",
  "tripDetail.emptyState.startPlanning",
  "tripDetail.companion.title",
  "tripDetail.companion.subtitle",
  "tripDetail.exportPdf",
  "tripDetail.exportCalendar",
  "tripDetail.calendarEmpty",
  "tripDetail.calendarFailed",
  "tripDetail.startTrip",
  "tripDetail.completeTrip",
  "collaborators.membersButton",
  "share.button",
  "trips.sharedBadge",

  // components/trips/TripSharingSection.tsx, lib/hooks/useTripSharing.ts
  "sharing.title",
  "sharing.description",
  "sharing.on",
  "sharing.off",
  "sharing.linkLabel",
  "sharing.start",
  "sharing.starting",
  "sharing.startConfirmTitle",
  "sharing.startConfirmMessage",
  "sharing.startConfirm",
  "sharing.startError",
  "sharing.copy",
  "sharing.copied",
  "sharing.copyError",
  "sharing.stop",
  "sharing.stopping",
  "sharing.stopConfirmTitle",
  "sharing.stopConfirmMessage",
  "sharing.stopConfirm",
  "sharing.stopError",
  "sharing.stopped",
  "sharing.loadError",
  "sharing.shareError",
  "sharing.linkReady",
  "sharing.linkInSettings",

  // app/shared/[token].tsx
  "sharedTrip.eyebrow",
  "sharedTrip.pageTitle",
  "sharedTrip.summary",
  "sharedTrip.home",
  "sharedTrip.loading",
  "sharedTrip.empty",
  "sharedTrip.goneTitle",
  "sharedTrip.goneBody",
  "sharedTrip.errorTitle",
  "sharedTrip.errorBody",
  "sharedTrip.closingTitle",
  "sharedTrip.closingBody",
  "sharedTrip.openApp",
  "sharedTrip.planOwn",

  // app/(tabs)/settings.tsx
  "settings.account",
  "settings.deleteAccount",
  "settings.deleteWarning",
  "settings.deleteConfirm",
  "settings.typeDelete",
  "settings.deleting",
  "settings.exportData",
  "settings.exported",
  "settings.exporting",
  "settings.exportFailed",
  "settings.deleteFailed",
  "settings.signedOut",
  "settings.data.title",
  "settings.data.description",
  "settings.appearance.title",
  "settings.appearance.light",
  "settings.appearance.dark",
  "settings.appearance.system",
  "settings.legal.title",
  "settings.legal.privacy",
  "settings.legal.terms",
  "settings.feedback.title",
  "settings.feedback.description",
  "settings.feedback.send",
  "common.cancel",
  "common.signOut",

  // app/trips/new.tsx
  "tripCreate.heading",
  "tripCreate.lede",
  "tripCreate.datesHint",
  "tripCreate.dateUnfinished",
  "tripCreate.submitting",
  "tripCreate.dateRangeError",
  "tripCreate.createError",
  "tripCreate.whereLabel",
  "tripCreate.wherePlaceholder",
  "tripCreate.descriptionLabel",
  "tripCreate.descriptionPlaceholder",
  "tripCreate.startDate",
  "tripCreate.endDate",
  "tripCreate.submit",

  // app/trips/[tripId]/settings.tsx
  "tripSettings.editTitle",
  "tripSettings.editDescription",
  "tripSettings.editStartDate",
  "tripSettings.editEndDate",
  "tripSettings.save",
  "tripSettings.saving",
  "tripSettings.deleteTrip",
  "tripSettings.deleteWarning",
  "tripSettings.deleteConfirm",
  "tripSettings.deleting",
  "tripSettings.title",
  "tripSettings.details",
  "tripSettings.ownerOnly",
  "tripSettings.noDates",
  "tripSettings.datesReversed",
  "tripSettings.saved",
  "tripSettings.saveError",
  "tripSettings.people",
  "tripSettings.managePeople",
  "tripSettings.seePeople",
  "tripSettings.deleteDescription",
  "tripSettings.deleteError",
  "tripSettings.loadError",
  "tripSettings.loadErrorSubtitle",

  // app/trips/[tripId]/members.tsx, components/collaborators/InviteForm.tsx
  "collaborators.title",
  "collaborators.role.owner",
  "collaborators.role.editor",
  "collaborators.role.viewer",
  "collaborators.roleHint.editor",
  "collaborators.roleHint.viewer",
  "collaborators.pending",
  "collaborators.inviteTitle",
  "collaborators.inviteDescription",
  "collaborators.emailLabel",
  "collaborators.emailPlaceholder",
  "collaborators.roleLabel",
  "collaborators.sendInvite",
  "collaborators.inviting",
  "collaborators.invalidEmail",
  "collaborators.inviteSent",
  "collaborators.inviteError",
  "collaborators.inviteEmailFallback",
  "collaborators.inviteNotEmailed",
  "collaborators.copyLink",
  "collaborators.linkCopied",
  "collaborators.removeTitle",
  "collaborators.removeConfirm",
  "collaborators.removeLabel",
  "collaborators.removeError",
  "collaborators.loadError",
  "collaborators.tripMissing",
  "collaborators.ownerOnly",
  "collaborators.maxReached",
  "collaborators.listTitle",
  "collaborators.listHidden",
  "collaborators.theOwner",
  "collaborators.inviteTooMany",
  "collaborators.copyFailed",

  // app/trips/[tripId]/bookings.tsx, components/bookings/AddBookingForm.tsx
  "bookings.title",
  "bookings.addTitle",
  "bookings.addDescription",
  "bookings.pasteLabel",
  "bookings.pastePlaceholder",
  "bookings.addBooking",
  "bookings.adding",
  "bookings.added",
  "bookings.updated",
  "bookings.addError",
  "bookings.addFailed",
  "bookings.alreadyThere",
  "bookings.tooLong",
  "bookings.listUnknown",
  "bookings.savedCopy",
  "bookings.notSaved",
  "bookings.signedOut",
  "bookings.addNotAllowed",
  "bookings.addNotABooking",
  "bookings.pictures.add",
  "bookings.pictures.opening",
  "bookings.pictures.remove",
  "bookings.pictures.tooMany",
  "bookings.pictures.unreadable",
  "bookings.pictures.failed",
  "bookings.pictures.notABooking",
  "bookings.pictures.addError",
  "bookings.pictures.refused",
  "bookings.pictures.tooSlow",
  "bookings.pictures.leftOut",
  "bookings.emptyTitle",
  "bookings.emptySubtitle",
  "bookings.loadErrorSubtitle",
  "bookings.deleteTitle",
  "bookings.deleteConfirm",
  "bookings.deleteLabel",
  "bookings.deleteError",
  "bookings.offline",
  "bookings.untitled",

  // app/trips/invite.tsx
  "invite.title",
  "invite.subtitle",
  "invite.acceptButton",
  "invite.accepting",
  "invite.successTitle",
  "invite.successSubtitle",
  "invite.viewTrip",
  "invite.goHome",
  "invite.invalidTitle",
  "invite.invalidSubtitle",
  "invite.errorExpired",
  "invite.errorAlreadyAccepted",
  "invite.errorGeneric",
  "invite.errorWrongAccount",
  "invite.errorNotFound",
  "invite.signInToAccept",
  "invite.signIn",

];

describe("i18n - translation key integrity", () => {
  it.each(KEYS_USED_IN_APP)(
    "t(\"%s\") resolves to a non-empty string (not the raw key)",
    (key) => {
      const value = i18n.t(key);
      // i18next returns the key itself when the translation is missing
      expect(value).not.toBe(key);
      expect(value.length).toBeGreaterThan(0);
    },
  );
});

// ---------------------------------------------------------------------------
// Nested key access — verifies the dot-separated key path works for
// deeply nested JSON like trips.status.planning
// ---------------------------------------------------------------------------
describe("i18n - nested key access", () => {
  it("resolves trips.status.planning to 'Planning'", () => {
    expect(i18n.t("trips.status.planning")).toBe("Planning");
  });

  it("resolves trips.status.active to 'Active'", () => {
    expect(i18n.t("trips.status.active")).toBe("Active");
  });

  it("resolves trips.status.completed to 'Completed'", () => {
    expect(i18n.t("trips.status.completed")).toBe("Completed");
  });

  it("returns the key for a non-existent nested path", () => {
    const bogusKey = "trips.status.nonExistent";
    expect(i18n.t(bogusKey)).toBe(bogusKey);
  });
});

// ---------------------------------------------------------------------------
// Synchronous initialization — the I18nProvider relies on
// i18n.isInitialized being true immediately after the module-level init()
// so that children render on the first pass (no flash of null).
// ---------------------------------------------------------------------------
describe("i18n - synchronous initialization", () => {
  it("is initialized immediately when resources are provided inline", () => {
    expect(i18n.isInitialized).toBe(true);
  });

  it("has 'en' as the current language", () => {
    expect(i18n.language).toBe("en");
  });

  it("has the translation resource bundle loaded", () => {
    const bundle = i18n.getResourceBundle("en", "translation");
    expect(bundle).toBeDefined();
    expect(bundle.common).toBeDefined();
    expect(bundle.common.appName).toBe("Toqui");
  });
});

// ---------------------------------------------------------------------------
// en.json structural sanity — no empty strings or null values that would
// silently render blank UI.
// ---------------------------------------------------------------------------
describe("i18n - en.json has no empty or null values", () => {
  function flattenObject(
    obj: Record<string, unknown>,
    prefix = "",
  ): Array<[string, unknown]> {
    const entries: Array<[string, unknown]> = [];
    for (const [key, value] of Object.entries(obj)) {
      const path = prefix ? `${prefix}.${key}` : key;
      if (typeof value === "object" && value !== null && !Array.isArray(value)) {
        entries.push(
          ...flattenObject(value as Record<string, unknown>, path),
        );
      } else {
        entries.push([path, value]);
      }
    }
    return entries;
  }

  const allEntries = flattenObject(en as Record<string, unknown>);

  it.each(allEntries)(
    "key \"%s\" has a non-empty string value",
    (_key, value) => {
      expect(typeof value).toBe("string");
      expect((value as string).trim().length).toBeGreaterThan(0);
    },
  );
});

describe("i18n - plurals", () => {
  it("counts a template's days in the singular and the plural", () => {
    expect(i18n.t("templates.duration", { count: 1 })).toBe("1 day");
    expect(i18n.t("templates.duration", { count: 3 })).toBe("3 days");
  });

  it("counts down to a trip, with tomorrow for one day", () => {
    expect(i18n.t("tripsHome.nextUp", { count: 1 })).toBe("Next up, tomorrow");
    expect(i18n.t("tripsHome.nextUp", { count: 89 })).toBe("Next up, in 89 days");
    expect(i18n.t("tripPage.daysToGo", { count: 1 })).toBe("1 day to go");
    expect(i18n.t("tripPage.daysToGo", { count: 89 })).toBe("89 days to go");
    expect(i18n.t("tripPage.nights", { count: 1 })).toBe("1 night");
    expect(i18n.t("tripPage.nights", { count: 3 })).toBe("3 nights");
    expect(i18n.t("tripPage.openDays", { count: 4 })).toBe("4 open days");
  });
});
