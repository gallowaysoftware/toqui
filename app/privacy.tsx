import { View, StyleSheet, ScrollView } from "react-native";
import { Text } from "@/components/ui/Text";
import { useTheme } from "@/lib/theme";

export default function PrivacyScreen() {
  const { colors } = useTheme();

  const styles = StyleSheet.create({
    container: { flex: 1, backgroundColor: colors.surface },
    content: { padding: 24, paddingBottom: 48 },
    title: {
      fontSize: 28,
      fontWeight: "bold",
      marginBottom: 8,
      color: colors.textPrimary,
    },
    lastUpdated: {
      fontSize: 14,
      color: colors.textSecondary,
      marginBottom: 24,
    },
    sectionTitle: {
      fontSize: 20,
      fontWeight: "700",
      marginTop: 28,
      marginBottom: 12,
      color: colors.textPrimary,
    },
    subsectionTitle: {
      fontSize: 17,
      fontWeight: "600",
      marginTop: 16,
      marginBottom: 8,
      color: colors.textPrimary,
    },
    text: {
      fontSize: 16,
      color: colors.textSecondary,
      lineHeight: 24,
      marginBottom: 12,
    },
    bulletContainer: {
      flexDirection: "row",
      paddingLeft: 16,
      marginBottom: 6,
    },
    bullet: {
      fontSize: 16,
      color: colors.textSecondary,
      lineHeight: 24,
      marginRight: 8,
    },
    bulletText: {
      fontSize: 16,
      color: colors.textSecondary,
      lineHeight: 24,
      flex: 1,
    },
  });

  const Bullet = ({ children }: { children: string }) => (
    <View style={styles.bulletContainer}>
      <Text style={styles.bullet}>{"\u2022"}</Text>
      <Text style={styles.bulletText}>{children}</Text>
    </View>
  );

  return (
    <ScrollView style={styles.container} contentContainerStyle={styles.content}>
      <Text style={styles.title}>Privacy Policy</Text>
      <Text style={styles.lastUpdated}>Last updated: December 26, 2026</Text>

      <Text style={styles.text}>
        Galloway Software Solutions Inc. ("we," "us," or "our") operates Toqui,
        an AI-powered travel planning application available on web, iOS, and Android. This
        Privacy Policy explains how we collect, use, share, and protect your
        personal information when you use Toqui (the "Service").
      </Text>
      <Text style={styles.text}>
        By using Toqui, you agree to the collection and use of information as
        described in this policy. If you do not agree, please do not use the
        Service.
      </Text>

      <Text style={styles.sectionTitle}>1. Information We Collect</Text>

      <Text style={styles.subsectionTitle}>Account Information</Text>
      <Text style={styles.text}>
        When you create an account (email + password, or Google OAuth when
        your server has it enabled), we collect:
      </Text>
      <Bullet>Name</Bullet>
      <Bullet>Email address</Bullet>
      <Bullet>Profile picture (Google sign-in only)</Bullet>

      <Text style={styles.subsectionTitle}>Trip and Chat Data</Text>
      <Text style={styles.text}>
        When you use Toqui to plan trips, we collect:
      </Text>
      <Bullet>Trip details (destinations, dates, preferences)</Bullet>
      <Bullet>Chat messages you send to the AI travel companion</Bullet>
      <Bullet>AI-generated responses and itineraries</Bullet>
      <Bullet>Bookings and reservation details you add or forward to us</Bullet>
      <Bullet>Exported itineraries (PDF and calendar files)</Bullet>

      <Text style={styles.subsectionTitle}>Location Data</Text>
      <Text style={styles.text}>
        When you use the travel companion feature, we may collect your
        approximate location to provide location-relevant travel suggestions.
        You can control location access through your device settings.
      </Text>

      <Text style={styles.subsectionTitle}>Booking Import</Text>
      <Text style={styles.text}>
        If you import a booking by pasting a confirmation email — or, when
        your server operator has enabled it, by forwarding one to the
        server's import mailbox — the content is processed to extract the
        booking details. If you add a photo or screenshot instead, the AI
        provider is sent the picture to copy out its text; Toqui does not keep
        the picture. The text is kept with the booking, so that the
        assistant can answer your questions about it, until the booking is
        deleted. An email you forward also stays in the import mailbox for as
        long as the server operator, or their email provider, keeps it there.
      </Text>

      <Text style={styles.subsectionTitle}>Usage and Device Information</Text>
      <Text style={styles.text}>
        We automatically collect standard technical information including device
        type, operating system, app version, and general usage patterns to
        maintain and improve the Service.
      </Text>
      <Text style={styles.text}>
        Each chat message you send also carries your device's time zone, so
        that the assistant knows what today's date is where you are. We use
        it to work out the date for that message and do not store it; the AI
        provider is given the date, not the time zone.
      </Text>

      <Text style={styles.subsectionTitle}>Analytics</Text>
      <Text style={styles.text}>
        Toqui does not run product analytics. We do not collect behavioural
        metrics, session recordings, or any third-party analytics signal. The
        only telemetry the app emits is the standard request/response traffic
        required to call the backend API.
      </Text>

      <Text style={styles.sectionTitle}>2. How We Use Your Information</Text>
      <Text style={styles.text}>We use your information to:</Text>
      <Bullet>Provide, operate, and improve the Service</Bullet>
      <Bullet>
        Generate personalized travel plans and recommendations through our AI
        system
      </Bullet>
      <Bullet>Manage your account</Bullet>
      <Bullet>
        Send transactional emails (welcome and collaboration invites)
      </Bullet>
      <Bullet>
        Read the booking confirmations you add to populate your trip details
      </Bullet>
      <Bullet>Detect and prevent fraud or abuse</Bullet>
      <Bullet>Comply with legal obligations</Bullet>

      <Text style={styles.sectionTitle}>
        3. AI Processing and Third-Party AI Services
      </Text>
      <Text style={styles.text}>
        Toqui sends your chat messages and relevant trip context to the AI
        provider configured by your server operator (e.g. Google Gemini,
        Anthropic Claude, or a self-hosted model) to power the travel planning
        features. Third-party providers process data according to their own
        privacy policies and data processing agreements; a self-hosted model
        keeps this data on infrastructure the operator controls.
      </Text>
      <Text style={styles.text}>
        We also use Google Places API and Google Custom Search API to provide
        location information and search results relevant to your trip planning.
      </Text>
      <Text style={styles.text}>
        AI-generated content (itineraries, suggestions, recommendations) is
        created algorithmically and may not always be accurate. We do not
        guarantee the accuracy of AI outputs.
      </Text>

      <Text style={styles.sectionTitle}>
        4. How We Share Your Information
      </Text>
      <Text style={styles.text}>
        We do not sell your personal information. We share information only in
        these circumstances:
      </Text>
      <Bullet>
        Service providers: the hosting infrastructure the operator of your
        Toqui server has chosen, and the configured AI provider (e.g.
        Google Gemini, Anthropic, or a self-hosted model)
      </Bullet>
      <Bullet>
        Maps and weather: when a trip's map is shown, your device fetches map
        images from OpenStreetMap (on the web) or CARTO (in the mobile apps),
        which receive your IP address and the area being shown. A trip's
        forecast is fetched from Open-Meteo, which receives your IP address
        and the coordinates and dates the forecast is for
      </Bullet>
      <Bullet>
        Place lookups: to put a trip's places on its map, our servers may
        send their names and addresses (a hotel's address, an airport, a
        sight the assistant suggested) to a lookup service, Google or
        OpenStreetMap. Nothing about your account is sent with them. We keep
        each answer for about 90 days, apart from your trips, so that the
        same place is not asked for twice
      </Bullet>
      <Bullet>
        People on your trip: everyone you plan a trip with sees all its
        bookings, whoever added them, with their confirmation codes and prices.
        The text of an email you forward is not shown to them
      </Bullet>
      <Bullet>
        Shared trips: If you share a trip via a public link, the trip details
        visible on that page are accessible to anyone with the link
      </Bullet>
      <Bullet>
        Legal requirements: We may disclose information if required by law,
        regulation, legal process, or governmental request
      </Bullet>
      <Bullet>
        Business transfers: In connection with a merger, acquisition, or sale of
        assets, your information may be transferred as a business asset
      </Bullet>

      <Text style={styles.sectionTitle}>5. Data Storage and Security</Text>
      <Text style={styles.text}>
        All of your data — account, trips, bookings, and chat history — is
        stored in a PostgreSQL database on the infrastructure chosen by the
        operator of your Toqui server.
      </Text>
      <Text style={styles.text}>
        Authentication tokens are stored securely on your device: in the
        system keychain (iOS) or keystore (Android) on native platforms, and
        in browser local storage on web. We use encrypted connections (TLS) for all
        data in transit. We do not use cookies for authentication.
      </Text>
      <Text style={styles.text}>
        While we implement industry-standard security measures, no method of
        transmission or storage is 100% secure. We cannot guarantee absolute
        security.
      </Text>

      <Text style={styles.sectionTitle}>6. Data Retention</Text>
      <Text style={styles.text}>
        We retain your data for as long as your account is active, with one
        exception: chat history for a completed trip is permanently deleted
        after your server's configured retention period — 90 days by default;
        your server operator may configure a longer period or retain chat
        until the trip or account is deleted. Completed trips themselves are
        archived but remain accessible in your account. If you delete your
        account, all of your personal data is deleted, subject to any legal
        retention requirements.
      </Text>

      <Text style={styles.sectionTitle}>7. Your Rights</Text>
      <Text style={styles.text}>
        You have the following rights regarding your personal data:
      </Text>
      <Bullet>
        Access: You can request a copy of the personal data we hold about you
      </Bullet>
      <Bullet>
        Deletion: You can request deletion of your account and associated data
        (GDPR Article 17)
      </Bullet>
      <Bullet>
        Portability: You can request an export of your data in a portable format
        (GDPR Article 20)
      </Bullet>
      <Bullet>
        Correction: You can request correction of inaccurate personal data
      </Bullet>
      <Bullet>
        Objection: You can object to certain processing of your data
      </Bullet>
      <Text style={styles.text}>
        To exercise any of these rights, contact us at privacy@toqui.travel. We
        will respond to requests within 30 days.
      </Text>

      <Text style={styles.sectionTitle}>8. Children's Privacy</Text>
      <Text style={styles.text}>
        Toqui is not intended for users under the age of 18. We do not
        knowingly collect personal information from
        anyone under 18. If we learn that we have collected personal data from a
        user under 18, we will delete that information promptly. If you believe
        a child under 18 has provided us with personal information, please
        contact us at privacy@toqui.travel.
      </Text>

      <Text style={styles.sectionTitle}>
        9. Cookies and Tracking Technologies
      </Text>
      <Text style={styles.text}>
        Toqui does not use cookies for authentication or tracking. On the web
        version, authentication tokens are stored in browser local storage. We
        do not run analytics and do not use third-party tracking cookies or
        advertising pixels.
      </Text>

      <Text style={styles.sectionTitle}>
        10. International Data Transfers
      </Text>
      <Text style={styles.text}>
        Your data is processed and stored wherever the operator of your Toqui
        server hosts it, and by the configured AI provider per their own
        policies. We take steps to ensure your data is treated securely and in
        accordance with this Privacy Policy regardless of where it is
        processed.
      </Text>

      <Text style={styles.sectionTitle}>
        11. California Privacy Rights (CCPA)
      </Text>
      <Text style={styles.text}>
        If you are a California resident, you have additional rights under the
        California Consumer Privacy Act, including the right to know what
        personal information we collect, the right to request deletion, and the
        right to opt out of the sale of personal information. We do not sell
        personal information. To exercise your California privacy rights,
        contact us at privacy@toqui.travel.
      </Text>

      <Text style={styles.sectionTitle}>12. Changes to This Policy</Text>
      <Text style={styles.text}>
        We may update this Privacy Policy from time to time. We will notify you
        of material changes by posting the updated policy within the app and
        updating the "Last updated" date. Your continued use of the Service
        after changes are posted constitutes acceptance of the updated policy.
      </Text>

      <Text style={styles.sectionTitle}>13. Contact Us</Text>
      <Text style={styles.text}>
        If you have questions or concerns about this Privacy Policy or our data
        practices, contact us at:
      </Text>
      <Text style={styles.text}>
        Galloway Software Solutions Inc.{"\n"}
        Email: privacy@toqui.travel{"\n"}
        Website: https://toqui.travel
      </Text>
    </ScrollView>
  );
}
