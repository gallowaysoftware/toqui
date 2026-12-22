import { useState } from "react";
import { ActivityIndicator, ScrollView, StyleSheet, View } from "react-native";
import { useLocalSearchParams } from "expo-router";
import { useTranslation } from "react-i18next";
import { X } from "lucide-react-native";
import { InviteForm } from "@/components/collaborators/InviteForm";
import { MemberAvatar } from "@/components/collaborators/MemberAvatar";
import { SettingsSection } from "@/components/settings/SettingsSection";
import { Button } from "@/components/ui/Button";
import { Eyebrow } from "@/components/ui/Eyebrow";
import { IconButton } from "@/components/ui/IconButton";
import { Notice } from "@/components/ui/Notice";
import { Pill } from "@/components/ui/Pill";
import { Text } from "@/components/ui/Text";
import { useAuth } from "@/lib/auth";
import { confirmDestructive } from "@/lib/confirm";
import { fonts, READING_WIDTH, space } from "@/lib/design";
import {
  type Collaborator,
  useCollaborators,
  useRemoveCollaborator,
} from "@/lib/hooks/useCollaborators";
import { useTrip } from "@/lib/hooks/useTrips";
import { useTheme } from "@/lib/theme";

// The server's own limit (maxInvitesPerTrip) on invitations, accepted or not; the owner is not one.
const MAX_COLLABORATORS = 10;

export default function TripMembersScreen() {
  const { t } = useTranslation();
  const { tripId } = useLocalSearchParams<{ tripId: string }>();
  const { colors } = useTheme();
  const { user } = useAuth();
  const { trip, isLoading: tripLoading } = useTrip(tripId!);
  const {
    collaborators,
    hasData: listRead,
    isLoading: listLoading,
    isError: listErrored,
    isForbidden: listHidden,
    refetch,
  } = useCollaborators(tripId!);
  // A refetch that fails still leaves the list read before it.
  const listFailed = listErrored && !listRead;
  const remove = useRemoveCollaborator();
  const [removeFailed, setRemoveFailed] = useState<string | null>(null);

  if (tripLoading || listLoading) {
    return (
      <View style={styles.center}>
        <ActivityIndicator color={colors.accent} />
      </View>
    );
  }

  if (!trip) {
    return (
      <View style={styles.center}>
        <Text style={[styles.note, { color: colors.textSecondary }]}>
          {t("collaborators.tripMissing")}
        </Text>
      </View>
    );
  }

  const isOwner = user != null && trip.userId === user.id;

  // The server lists the people invited; the owner is on the trip itself, and
  // their address is not something the trip tells anyone else.
  const people: Collaborator[] = [
    {
      id: "owner",
      email: isOwner && user ? user.email : t("collaborators.theOwner"),
      role: "owner",
      invitedAt: "",
      acceptedAt: "",
      userId: trip.userId,
    },
    ...collaborators,
  ];

  const handleRemove = async (person: Collaborator) => {
    const confirmed = await confirmDestructive({
      title: t("collaborators.removeTitle"),
      message: t("collaborators.removeConfirm", { email: person.email }),
      confirmLabel: t("common.remove"),
      cancelLabel: t("common.cancel"),
    });
    if (!confirmed) return;
    setRemoveFailed(null);
    remove.mutate(
      { tripId: tripId!, email: person.email },
      { onError: () => setRemoveFailed(person.email) },
    );
  };

  return (
    <ScrollView
      style={{ backgroundColor: colors.surfaceSecondary }}
      contentContainerStyle={styles.content}
    >
      <View style={styles.column}>
        <Eyebrow numberOfLines={1}>{trip.title}</Eyebrow>

        <SettingsSection
          title={t("collaborators.listTitle")}
          testID="members-list"
        >
          {listHidden ? (
            <Text
              style={[styles.note, { color: colors.textSecondary }]}
              testID="members-hidden"
            >
              {t("collaborators.listHidden")}
            </Text>
          ) : listFailed ? (
            <Notice
              tone="error"
              message={t("collaborators.loadError")}
              testID="members-load-error"
            >
              <Button
                variant="outline"
                label={t("common.retry")}
                onPress={() => void refetch()}
                style={styles.start}
                testID="members-retry"
              />
            </Notice>
          ) : null}
          <View>
            {(listFailed || listHidden ? [] : people).map((person) => {
              const owner = person.role === "owner";
              return (
                <View
                  key={person.id}
                  style={[styles.row, { borderTopColor: colors.border }]}
                  testID={`member-${person.id}`}
                >
                  {/* The avatar names itself with the address the row already reads out. */}
                  <View aria-hidden>
                    <MemberAvatar identity={person.email} size={36} />
                  </View>
                  <View style={styles.who}>
                    <Text
                      numberOfLines={1}
                      style={[styles.email, { color: colors.textPrimary }]}
                    >
                      {person.email}
                    </Text>
                    <View style={styles.pills}>
                      <Pill
                        label={t(`collaborators.role.${person.role}`)}
                        tone={owner ? "accent" : "neutral"}
                      />
                      {!owner && !person.acceptedAt ? (
                        <Pill label={t("collaborators.pending")} tone="teal" />
                      ) : null}
                    </View>
                  </View>
                  {isOwner && !owner ? (
                    <IconButton
                      label={t("collaborators.removeLabel", {
                        email: person.email,
                      })}
                      icon={() => <X color={colors.textSecondary} size={18} />}
                      onPress={() => void handleRemove(person)}
                      disabled={remove.isPending}
                      testID={`member-remove-${person.id}`}
                    />
                  ) : null}
                </View>
              );
            })}
          </View>
          {removeFailed ? (
            <Notice
              tone="error"
              message={t("collaborators.removeError", { email: removeFailed })}
              testID="members-remove-error"
            />
          ) : null}
        </SettingsSection>

        {isOwner ? (
          <SettingsSection
            title={t("collaborators.inviteTitle")}
            description={t("collaborators.inviteDescription")}
            testID="members-invite"
          >
            <InviteForm
              tripId={tripId!}
              full={collaborators.length >= MAX_COLLABORATORS}
            />
          </SettingsSection>
        ) : listHidden ? null : (
          <Text style={[styles.note, { color: colors.textSecondary }]}>
            {t("collaborators.ownerOnly")}
          </Text>
        )}
      </View>
    </ScrollView>
  );
}

const styles = StyleSheet.create({
  center: {
    flex: 1,
    justifyContent: "center",
    alignItems: "center",
    padding: space.xl,
  },
  content: { padding: space.lg, paddingBottom: space.xxxl },
  column: { width: "100%", maxWidth: READING_WIDTH, gap: space.lg },
  row: {
    flexDirection: "row",
    alignItems: "center",
    gap: space.md,
    paddingVertical: space.md,
    borderTopWidth: 1,
  },
  who: { flex: 1, gap: space.xs },
  email: { fontFamily: fonts.bodySemibold, fontSize: 15 },
  pills: { flexDirection: "row", gap: space.sm },
  note: { fontSize: 14, lineHeight: 20 },
  start: { alignSelf: "flex-start" },
});
