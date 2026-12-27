//go:build integration

package integration

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gallowaysoftware/toqui/backend/internal/dbgen"
)

func otherMail(kind, bookingType, code, provider, title, start, end, details string) string {
	return fmt.Sprintf(`{"mail_kind":%q,"type":%q,"confirmation_code":%q,"provider":%q,"title":%q,"start_time":%q,"end_time":%q,"timezone":"Europe/Paris","details":%s}`,
		kind, bookingType, code, provider, title, start, end, details)
}

func table(kind, code, name, start string) string {
	return otherMail(kind, "restaurant", code, "TheFork", "Dinner at "+name, start, "", fmt.Sprintf(`{"restaurant_name":%q}`, name))
}

func ride(kind, code, number, from, to, start string) string {
	return otherMail(kind, "train", code, "SBB", "Train "+from+" to "+to, start, "",
		fmt.Sprintf(`{"train_number":%q,"departure_station":%q,"arrival_station":%q,"seat":"61"}`, number, from, to))
}

func until(mail, end string) string {
	return strings.Replace(mail, `"end_time":""`, `"end_time":"`+end+`"`, 1)
}

func room(kind, code, name, from, to string) string {
	return otherMail(kind, "hotel", code, "Booking.com", name, from, to, fmt.Sprintf(`{"hotel_name":%q}`, name))
}

// A mail about another thing than the one booked is a booking of its own,
// whoever sold both and whatever code they share.
func TestIngestBooking_AnotherBookingDoesNotTakeTheFirstsPlace(t *testing.T) {
	env := NewTestEnv(t)
	env.CleanDB(t)
	user := datesTestUser(t, dbgen.New(env.Pool), "parent").ID
	const it, notice, off = "itinerary", "notice", "cancellation"
	bus := func(kind, from, to, start, end string) string {
		return otherMail(kind, "bus", "B77", "ASF", "Bus "+from+" to "+to, "2027-06-01T"+start, "2027-06-01T"+end, fmt.Sprintf(`{"route_number":"C46","departure_station":%q,"arrival_station":%q}`, from, to))
	}
	ferry := func(from, to, start string) string {
		return otherMail(it, "ferry", "F1", "Blue", "Ferry "+from+" to "+to, start, "", fmt.Sprintf(`{"departure_port":%q,"arrival_port":%q}`, from, to))
	}
	bare := func(kind, bookingType, code, title, start string) string {
		return otherMail(kind, bookingType, code, "", title, start, "", `{}`)
	}
	guided := func(kind, name, start string) string {
		return otherMail(kind, "tour", "GYG1", "GetYourGuide", name, start, "", fmt.Sprintf(`{"tour_name":%q}`, name))
	}
	rental := func(start, end string) string {
		return otherMail(it, "car_rental", "", "Hertz", "Hertz", start, end, `{"pickup_location":"Nice Airport","dropoff_location":"Nice Airport"}`)
	}
	on := func(day, mail string) string {
		return strings.Replace(mail, "{", fmt.Sprintf(`{"issued_at":%q,`, day), 1)
	}
	nice := ride(it, "X1", "6020", "Lyon", "Nice", "2027-05-22T10:00")
	luzern := ride(it, "BHK", "IR 2325 / EC 321", "Luzern", "Milano Centrale", "2027-05-30T13:18")
	for _, tc := range []struct {
		name  string
		mails []string
		want  string
	}{
		{"two tables of one site", []string{table(it, "", "Trattoria Mario", "2027-06-02T20:30"), table(it, "", "Trattoria Sostanza", "2027-06-03T20:00")},
			"Dinner at Trattoria Mario 06-02 18:30; Dinner at Trattoria Sostanza 06-03 18:00"},
		{"one table, sent twice", []string{table(it, "", "Canoe", "2027-06-02T20:30"), table(it, "", "Canoe", "2027-06-02T20:30")}, "Dinner at Canoe 06-02 18:30"},
		{"one table, moved", []string{table(it, "", "Canoe", "2027-06-02T20:30"), table(notice, "", "Canoe", "2027-06-03T20:00")}, "Dinner at Canoe 06-03 18:00"},
		{"one place on two nights", []string{table(it, "", "Canoe", "2027-06-02T20:30"), table(it, "", "Canoe", "2027-06-04T20:30")},
			"Dinner at Canoe 06-02 18:30; Dinner at Canoe 06-04 18:30"},
		{"the other table cancelled", []string{table(it, "", "Mario", "2027-06-02T20:30"), strings.Replace(table(off, "", "Sostanza", "2027-06-03T20:00"), "Dinner", "Cancelled: Dinner", 1)},
			"Cancelled: Dinner at Sostanza 06-03 18:00; Dinner at Mario 06-02 18:30"},
		{"two trains, one without a code", []string{ride(it, "R9W", "FR 9639", "Milano Centrale", "Firenze S. M. Novella", "2027-06-01T14:10"), ride(it, "", "4107", "Firenze S. M. Novella", "Siena", "2027-06-02T09:10")},
			"Train Firenze S. M. Novella to Siena 06-02 07:10; Train Milano Centrale to Firenze S. M. Novella 06-01 12:10"},
		{"two trains of one order", []string{ride(it, "5521", "TER 96", "Strasbourg", "Basel SBB", "2027-05-26T11:21"), ride(it, "5521", "IR 27 2465", "Basel SBB", "Luzern", "2027-05-27T10:04")},
			"Train Basel SBB to Luzern 05-27 08:04; Train Strasbourg to Basel SBB 05-26 09:21"},
		{"and each sent again", []string{ride(it, "5521", "TER 96", "Strasbourg", "Basel SBB", "2027-05-26T11:21"), ride(it, "5521", "IR 27 2465", "Basel SBB", "Luzern", "2027-05-27T10:04"),
			ride(it, "5521", "IR 27 2465", "Basel SBB", "Luzern", "2027-05-27T10:04"), ride(it, "5521", "TER 96", "Strasbourg", "Basel SBB", "2027-05-26T11:21")},
			"Train Basel SBB to Luzern 05-27 08:04; Train Strasbourg to Basel SBB 05-26 09:21"},
		{"there and back", []string{ride(it, "5521", "11", "Paris Est", "Strasbourg", "2027-05-26T11:21"), ride(it, "5521", "12", "Strasbourg", "Paris Est", "2027-05-28T10:04")},
			"Train Paris Est to Strasbourg 05-26 09:21; Train Strasbourg to Paris Est 05-28 08:04"},
		{"the platform of a train of a journey", []string{luzern, ride(notice, "BHK", "EC 321", "Arth-Goldau", "Milano Centrale", "2027-05-30T13:57")}, "Train Luzern to Milano Centrale 05-30 11:18"},
		{"and one the ticket does not number", []string{ride(it, "BHK", "IR 2325", "Luzern", "Milano Centrale", "2027-05-30T13:18"), ride(notice, "BHK", "EC 321", "Arth-Goldau", "Milano Centrale", "2027-05-30T13:57")},
			"Train Luzern to Milano Centrale 05-30 11:18"},
		{"a train moved", []string{luzern, ride(notice, "BHK", "EC 321", "Luzern", "Milano Centrale", "2027-05-30T14:18")}, "Train Luzern to Milano Centrale 05-30 12:18"},
		{"a train for another", []string{luzern, ride(notice, "BHK", "EC 323", "Luzern", "Milano Centrale", "2027-05-30T15:18")}, "Train Luzern to Milano Centrale 05-30 13:18"},
		{"two hotels under one code", []string{room(it, "AG1", "Hotel Lutetia", "2027-05-21T15:00", "2027-05-23T11:00"), room(it, "AG1", "Hotel Cathedrale", "2027-05-23T15:00", "2027-05-26T11:00")},
			"Hotel Cathedrale 05-23 13:00; Hotel Lutetia 05-21 13:00"},
		{"a stay made shorter, with no code", []string{room(it, "", "Hotel des Balances", "2027-05-26T15:00", "2027-05-29T11:00"), room(it, "", "Hotel des Balances", "2027-05-27T15:00", "2027-05-29T11:00")},
			"Hotel des Balances 05-27 13:00"},
		{"two stays at one hotel", []string{room(it, "", "Hotel Lutetia", "2027-05-20T15:00", "2027-05-21T11:00"), room(it, "", "Hotel Lutetia", "2027-05-25T15:00", "2027-05-26T11:00")},
			"Hotel Lutetia 05-20 13:00; Hotel Lutetia 05-25 13:00"},
		// One day, one order.
		{"a bus there and back in a day", []string{bus(it, "Lecco", "Bellagio", "09:00", "10:00"), bus(it, "Bellagio", "Lecco", "17:00", "18:00")},
			"Bus Bellagio to Lecco 06-01 15:00; Bus Lecco to Bellagio 06-01 07:00"},
		{"two ferries from one port", []string{ferry("Paros", "Antiparos", "2027-06-01T09:00"), ferry("Paros", "Naxos", "2027-06-01T17:00")},
			"Ferry Paros to Antiparos 06-01 07:00; Ferry Paros to Naxos 06-01 15:00"},
		{"two trains of one model", []string{ride(it, "R9", "FR 9639 Frecciarossa 1000", "Milano", "Firenze", "2027-06-01T09:00"), ride(it, "R9", "FR 9651 Frecciarossa 1000", "Firenze", "Roma", "2027-06-01T17:00")},
			"Train Firenze to Roma 06-01 15:00; Train Milano to Firenze 06-01 07:00"},
		{"news of a train not booked", []string{ride(it, "R9", "9011", "Paris", "Lyon", "2027-06-01T09:00"), ride(notice, "R9", "9014", "Paris", "Dijon", "2027-06-01T18:00")},
			"Train Paris to Dijon 06-01 16:00; Train Paris to Lyon 06-01 07:00"},
		{"a station written two ways", []string{ride(it, "R9", "FR 9639", "Milano Centrale", "Firenze S. M. Novella", "2027-06-01T14:10"), ride(notice, "R9", "FR 9639", "Milano Centrale", "Florence SMN", "2027-06-01T14:55")},
			"Train Milano Centrale to Firenze S. M. Novella 06-01 12:55"},
		// No name but the title.
		{"a second hotel by its title alone", []string{room(it, "AG1", "Hotel Lutetia", "2027-05-21T15:00", "2027-05-23T11:00"), bare(it, "hotel", "AG1", "Hotel Cathedrale", "2027-05-23T15:00")},
			"Hotel Cathedrale 05-23 13:00; Hotel Lutetia 05-21 13:00"},
		{"news of a hotel not booked", []string{room(it, "AG1", "Hotel Lutetia", "2027-05-21T15:00", "2027-05-23T11:00"), bare(notice, "hotel", "AG1", "Hotel Cathedrale", "2027-05-23T15:00")},
			"Hotel Cathedrale 05-23 13:00; Hotel Lutetia 05-21 13:00"},
		{"lunch and dinner by their titles", []string{bare(it, "restaurant", "", "Lunch at Mario", "2027-06-02T12:30"), bare(it, "restaurant", "", "Dinner at Sostanza", "2027-06-02T20:00")},
			"Dinner at Sostanza 06-02 18:00; Lunch at Mario 06-02 10:30"},
		{"one of two hotels cancelled by its title", []string{room(it, "AG1", "Hotel Lutetia", "2027-05-21T15:00", "2027-05-23T11:00"), room(it, "AG1", "Hotel Cathedrale", "2027-05-23T15:00", "2027-05-26T11:00"), bare(off, "hotel", "AG1", "Cancelled: Hotel Cathedrale", "")},
			"Cancelled: Hotel Cathedrale 05-23 13:00; Hotel Lutetia 05-21 13:00"},
		{"a table cancelled for another at its hour", []string{table(it, "", "Mario", "2027-05-21T20:30"), table(it, "", "Sostanza", "2027-05-21T20:30"), strings.Replace(table(off, "", "Mario", "2027-05-21T20:30"), "Dinner", "Cancelled: Dinner", 1)},
			"Cancelled: Dinner at Mario 05-21 18:30; Dinner at Sostanza 05-21 18:30"},
		{"a hotel cancelled in other words", []string{room(it, "H1", "Lutetia Paris", "2027-05-21T15:00", "2027-05-23T11:00"), strings.Replace(room(off, "H1", "Hotel Lutetia", "2027-05-21T15:00", "2027-05-23T11:00"), `"title":"Hotel Lutetia`, `"title":"Cancelled: Lutetia Paris`, 1)},
			"Cancelled: Lutetia Paris 05-21 13:00"},
		{"two orders of one hotel in one mail's day", []string{on("2026-12-01", room(it, "AG1", "Airport Hotel", "2027-05-21T15:00", "2027-05-22T11:00")), on("2026-12-01", room(it, "AG1", "Airport Hotel", "2027-05-30T15:00", "2027-05-31T11:00"))},
			"Airport Hotel 05-21 13:00; Airport Hotel 05-30 13:00"},
		// Mails that come again.
		{"after a train was changed", []string{ride(it, "X1", "6010", "Paris", "Lyon", "2027-05-20T09:00"), nice, ride(notice, "X1", "6024", "Lyon", "Nice", "2027-05-23T10:00"), nice},
			"Train Lyon to Nice 05-23 08:00; Train Paris to Lyon 05-20 07:00"},
		{"after a table was moved", []string{table(it, "", "Canoe", "2027-06-02T20:30"), table(notice, "", "Canoe", "2027-06-03T20:00"), table(it, "", "Canoe", "2027-06-02T20:30")}, "Dinner at Canoe 06-03 18:00"},
		{"an older ticket after news of its change", []string{on("2026-12-10", ride(notice, "X1", "6024", "Lyon", "Nice", "2027-05-23T10:00")), on("2026-12-01", nice)}, "Train Lyon to Nice 05-23 08:00"},
		// A journey and its trains.
		{"the platform of the first train", []string{luzern, ride(notice, "BHK", "IR 2325", "Luzern", "Arth-Goldau", "2027-05-30T13:18")}, "Train Luzern to Milano Centrale 05-30 11:18"},
		{"the first train's own ticket", []string{luzern, ride(it, "BHK", "IR 2325", "Luzern", "Arth-Goldau", "2027-05-30T13:18")}, "Train Luzern to Milano Centrale 05-30 11:18"},
		{"one train of it cancelled", []string{luzern, ride(off, "BHK", "EC 321", "Arth-Goldau", "Milano Centrale", "2027-05-30T13:57")}, "Part cancelled: Train Luzern to Milano Centrale 05-30 11:18"},
		// Names that share a word, and nothing else.
		{"two trattorias in a day", []string{table(it, "", "Trattoria Mario", "2027-06-02T12:30"), table(it, "", "Trattoria Sostanza", "2027-06-02T20:00")},
			"Dinner at Trattoria Mario 06-02 10:30; Dinner at Trattoria Sostanza 06-02 18:00"},
		{"news of a trattoria not booked", []string{table(it, "", "Trattoria Mario", "2027-06-02T20:30"), table(notice, "", "Trattoria Sostanza", "2027-06-03T20:00")},
			"Dinner at Trattoria Mario 06-02 18:30; Dinner at Trattoria Sostanza 06-03 18:00"},
		{"two tours of one order", []string{guided(it, "Guided tour of the Vatican", "2027-06-02T09:00"), guided(it, "Guided tour of the Colosseum", "2027-06-03T09:00")},
			"Guided tour of the Colosseum 06-03 07:00; Guided tour of the Vatican 06-02 07:00"},
		{"two hotels of one town", []string{room(it, "AG1", "Ibis Paris Bercy", "2027-05-21T15:00", "2027-05-23T11:00"), room(it, "AG1", "Novotel Paris Les Halles", "2027-05-23T15:00", "2027-05-26T11:00")},
			"Ibis Paris Bercy 05-21 13:00; Novotel Paris Les Halles 05-23 13:00"},
		{"to Lyon and back in a day", []string{ride(it, "R9", "6607", "Paris Gare de Lyon", "Lyon Part-Dieu", "2027-06-01T08:00"), ride(it, "R9", "6630", "Lyon Part-Dieu", "Paris Gare de Lyon", "2027-06-01T19:00")},
			"Train Lyon Part-Dieu to Paris Gare de Lyon 06-01 17:00; Train Paris Gare de Lyon to Lyon Part-Dieu 06-01 06:00"},
		{"on from one Hbf to the next", []string{ride(it, "R9", "1002", "München Hbf", "Nürnberg Hbf", "2027-06-01T08:00"), ride(it, "R9", "706", "Nürnberg Hbf", "Berlin Hbf", "2027-06-01T12:00")},
			"Train München Hbf to Nürnberg Hbf 06-01 06:00; Train Nürnberg Hbf to Berlin Hbf 06-01 10:00"},
		{"there and back on one line", []string{ride(it, "R9", "IC 8", "Bern HB", "Zürich HB", "2027-06-01T08:00"), ride(it, "R9", "IC 8", "Zürich HB", "Bern HB", "2027-06-01T18:00")},
			"Train Bern HB to Zürich HB 06-01 06:00; Train Zürich HB to Bern HB 06-01 16:00"},
		{"news of the next train", []string{ride(it, "R9", "9515", "Milano Centrale", "Bologna Centrale", "2027-06-01T08:00"), ride(notice, "R9", "9523", "Bologna Centrale", "Napoli Centrale", "2027-06-02T08:00")},
			"Train Bologna Centrale to Napoli Centrale 06-02 06:00; Train Milano Centrale to Bologna Centrale 06-01 06:00"},
		{"two trains by their titles", []string{bare(it, "train", "R9", "Train Paris to Lyon", "2027-06-02T08:00"), bare(it, "train", "R9", "Train Lyon to Nice", "2027-06-04T08:00")},
			"Train Lyon to Nice 06-04 06:00; Train Paris to Lyon 06-02 06:00"},
		// The newest mail first, as an inbox lists them.
		{"two nights, the later one first", []string{on("2026-12-10", table(it, "", "Canoe", "2027-06-04T20:30")), on("2026-12-01", table(it, "", "Canoe", "2027-06-02T20:30"))},
			"Dinner at Canoe 06-02 18:30; Dinner at Canoe 06-04 18:30"},
		{"two stays confirmed minutes apart", []string{on("2026-12-01T10:00:00Z", room(it, "AG1", "Airport Hotel", "2027-05-21T15:00", "2027-05-22T11:00")), on("2026-12-01T10:02:00Z", room(it, "AG1", "Airport Hotel", "2027-05-30T15:00", "2027-05-31T11:00"))},
			"Airport Hotel 05-21 13:00; Airport Hotel 05-30 13:00"},
		// News that calls things something else.
		{"a ferry late, its port by the city", []string{ferry("Piraeus", "Naxos", "2027-06-01T07:25"), strings.Replace(ferry("Athens", "Naxos", "2027-06-01T08:30"), it, notice, 1)}, "Ferry Piraeus to Naxos 06-01 06:30"},
		{"a ferry late, its island by another name", []string{ferry("Piraeus", "Santorini", "2027-06-01T07:25"), strings.Replace(ferry("Piraeus", "Thira", "2027-06-01T08:30"), it, notice, 1)}, "Ferry Piraeus to Santorini 06-01 06:30"},
		{"a stay moved, by no name", []string{room(it, "H1", "Hotel Lutetia", "2027-05-21T15:00", "2027-05-24T11:00"), bare(notice, "hotel", "H1", "Hotel stay in Paris", "2027-05-22T15:00")}, "Hotel Lutetia 05-22 13:00"},
		{"a tour by another name at its minute", []string{guided(it, "Colosseum, Forum and Palatine", "2027-06-02T09:00"), guided(notice, "Ancient Rome small-group walk", "2027-06-02T09:00")}, "Colosseum, Forum and Palatine 06-02 07:00"},
		{"a receipt for two hotels", []string{room(it, "AG1", "Hotel Lutetia", "2027-05-21T15:00", "2027-05-23T11:00"), room(it, "AG1", "Hotel Cathedrale", "2027-05-23T15:00", "2027-05-26T11:00"), bare(notice, "hotel", "AG1", "Payment receipt", "")},
			"Hotel Cathedrale 05-23 13:00; Hotel Lutetia 05-21 13:00"},
		{"another table cancelled by its title", []string{table(it, "", "Sostanza", "2027-06-02T20:30"), bare(off, "restaurant", "", "Cancelled: Dinner at Mario", "2027-06-02T19:00")},
			"Cancelled: Dinner at Mario 06-02 17:00; Dinner at Sostanza 06-02 18:30"},
		// Found by the third review.
		{"to the airport and back", []string{ride(it, "Z1", "", "Zürich HB", "Zürich Flughafen", "2027-06-01T08:00"), ride(it, "Z1", "", "Zürich Flughafen", "Zürich HB", "2027-06-08T08:00")},
			"Train Zürich Flughafen to Zürich HB 06-08 06:00; Train Zürich HB to Zürich Flughafen 06-01 06:00"},
		{"there and back by their titles", []string{bare(it, "train", "R9", "Train Paris to Lyon", "2027-06-02T08:00"), bare(it, "train", "R9", "Train Lyon to Paris", "2027-06-04T08:00")},
			"Train Lyon to Paris 06-04 06:00; Train Paris to Lyon 06-02 06:00"},
		{"news of a ferry not booked", []string{ferry("Paros", "Antiparos", "2027-06-01T09:00"), strings.Replace(ferry("Paros", "Naxos", "2027-06-01T17:00"), it, notice, 1)},
			"Ferry Paros to Antiparos 06-01 07:00; Ferry Paros to Naxos 06-01 15:00"},
		{"a stay after a stay", []string{room(it, "", "Hotel Lutetia", "2027-05-21T15:00", "2027-05-23T11:00"), room(it, "", "Hotel Lutetia", "2027-05-23", "2027-05-25")},
			"Hotel Lutetia 05-21 13:00; Hotel Lutetia 05-22 22:00"},
		{"news of the next hotel", []string{room(it, "AG1", "Ibis Paris Bercy", "2027-05-21T15:00", "2027-05-23T11:00"), room(notice, "AG1", "Novotel Paris Les Halles", "2027-05-23", "2027-05-26")},
			"Ibis Paris Bercy 05-21 13:00; Novotel Paris Les Halles 05-22 22:00"},
		{"from Lisbon to two towns", []string{ride(it, "P1", "", "Lisboa", "Porto", "2027-06-01T08:00"), ride(it, "P1", "", "Lisboa", "Faro", "2027-06-04T08:00")},
			"Train Lisboa to Faro 06-04 06:00; Train Lisboa to Porto 06-01 06:00"},
		{"one stay in the words of two", []string{room(it, "H1", "Lutetia Paris Rive Gauche", "2027-05-21T15:00", "2027-05-23T11:00"), strings.Replace(room(it, "H1", "Hotel Lutetia Paris 6e", "2027-05-21", "2027-05-23"), `"title":"Hotel Lutetia Paris 6e"`, `"title":"Lutetia Paris Rive Gauche"`, 1)},
			"Lutetia Paris Rive Gauche 05-21 13:00"},
		{"two flats of one house", []string{room(it, "AB1", "Apartment Sol 1", "2027-05-21", "2027-05-23"), room(it, "AB1", "Apartment Sol 2", "2027-05-21", "2027-05-23")},
			"Apartment Sol 1 05-20 22:00; Apartment Sol 2 05-20 22:00"},
		{"two hotels, with no last day", []string{room(it, "AG1", "Hilton Paris Opera", "2027-05-21T15:00", ""), room(it, "AG1", "Hilton Paris La Defense", "2027-05-21T14:00", "")},
			"Hilton Paris La Defense 05-21 12:00; Hilton Paris Opera 05-21 13:00"},
		{"news of a tour not booked, under the code of one", []string{bare(it, "tour", "V1", "Guided tour of the Vatican", "2027-06-02T09:00"), bare(notice, "tour", "V1", "Guided tour of the Colosseum", "2027-06-02T17:00")},
			"Guided tour of the Colosseum 06-02 15:00; Guided tour of the Vatican 06-02 07:00"},
		{"one train of a journey, twice", []string{until(ride(it, "J1", "TGV 9211, IR 2465", "Strasbourg", "Luzern", "2027-05-26T11:21"), "2027-05-26T15:00"), ride(it, "J1", "9211", "Strasbourg", "Basel SBB", "2027-05-26T11:21"), ride(it, "J1", "9211", "Strasbourg", "Basel SBB", "2027-05-26T11:21")},
			"Train Strasbourg to Luzern 05-26 09:21"},
		{"news of a lunch not booked", []string{table(it, "", "Sostanza", "2027-06-02T20:30"), bare(notice, "restaurant", "", "Lunch at Mario", "2027-06-02T12:30")},
			"Dinner at Sostanza 06-02 18:30; Lunch at Mario 06-02 10:30"},
		{"two trains one way, the later one first", []string{on("2026-12-01T10:02:00Z", ride(it, "X1", "9501", "Roma", "Firenze", "2027-06-04T08:00")), on("2026-12-01T10:00:00Z", ride(it, "X1", "9525", "Roma", "Firenze", "2027-06-01T08:00"))},
			"Train Roma to Firenze 06-01 06:00; Train Roma to Firenze 06-04 06:00"},
		{"an open ticket, twice", []string{table(it, "", "Canoe", ""), table(it, "", "Canoe", "")}, "Dinner at Canoe"},
		{"a rental made shorter, with no code", []string{rental("2027-05-21", "2027-05-25"), rental("2027-05-22", "2027-05-25")}, "Hertz 05-21 22:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripID := newTrip(t, env, user)
			for _, m := range tc.mails {
				pasteBooking(t, env, user, tripID, m)
			}
			var got, items string
			if err := env.Pool.QueryRow(context.Background(), `SELECT string_agg(title||coalesce(' '||to_char(start_time AT TIME ZONE 'UTC','MM-DD HH24:MI'),''), '; ' ORDER BY title, start_time) FROM bookings WHERE trip_id = $1`, tripID).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if err := env.Pool.QueryRow(context.Background(), `SELECT string_agg(title||coalesce(' '||to_char(start_time AT TIME ZONE 'UTC','MM-DD HH24:MI'),''), '; ' ORDER BY title, start_time) FROM itinerary_items WHERE trip_id = $1`, tripID).Scan(&items); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("booked %s\nwant   %s", got, tc.want)
			}
			if items != tc.want {
				t.Errorf("planned %s\nwant    %s", items, tc.want)
			}
		})
	}
	tripID := newTrip(t, env, user)
	pasteBooking(t, env, user, tripID, luzern)
	b := pasteBooking(t, env, user, tripID, otherMail(notice, "train", "BHK", "SBB", "Platform", "2027-05-30T13:18", "", `{"train_number":"IR 2325","platform":"5"}`)).Booking
	if !strings.Contains(b.DetailsJson, `"seat": "61"`) && !strings.Contains(b.DetailsJson, `"seat":"61"`) {
		t.Errorf("a platform took the seat away: %s", b.DetailsJson)
	}
	if _, err := env.Pool.Exec(context.Background(), `UPDATE bookings SET title = 'Our train', edited_by_person = TRUE WHERE id = $1`, b.Id); err != nil {
		t.Fatal(err)
	}
	b = pasteBooking(t, env, user, tripID, strings.Replace(ride(off, "BHK", "EC 321", "Arth-Goldau", "Milano Centrale", "2027-05-30T13:57"), "Train ", "Cancelled: Train ", 1)).Booking
	if b.Title != "Part cancelled: Our train" {
		t.Errorf("with one train of it cancelled, a journey the traveler named is called %q", b.Title)
	}
}
