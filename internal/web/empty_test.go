package web

import "testing"

// said is the field above the list on the pages of fixtures/empty.js.
const said = `document.querySelector('.page:not([hidden]) form.pad input')`

// onRow is whether a row with these words has the focus.
func onRow(words string) string {
	return `document.activeElement.matches('[data-row]') && document.activeElement.innerText.includes(` + quoted(words) + `)`
}

// onButton is whether the button with this name has the focus.
func onButton(name string) string {
	return `document.activeElement.matches('.page:not([hidden]) .empty button') && document.activeElement.innerText.startsWith(` + quoted(name) + `)`
}

// both runs a test on the list with a detail beside it and on the table.
func both(t *testing.T, f func(t *testing.T, r *rig, page string)) {
	for _, page := range []string{"empty-list", "empty-table"} {
		t.Run(page, func(t *testing.T) {
			r := open(t, options{Fixtures: true, Path: "board"})
			r.See("The board is here.")
			r.Press("Escape")
			r.Visit(page)
			r.See("None")
			f(t, r, page)
		})
	}
}

// TestEmptyListTakesTheFocus arrives on a list without items, first from another page and then from a field that was just sent.
func TestEmptyListTakesTheFocus(t *testing.T) {
	both(t, func(t *testing.T, r *rig, page string) {
		r.Until("the focus on the button", onButton("New"))
		r.Shot(page)
		r.ReachBack("Say")
		r.Type("hello")
		r.Press("Enter")
		r.Until("the focus on the button again", onButton("New"))
		r.Press("n")
		r.See("Made by hand")
		r.Until("the field as it was sent", said+`.value === 'hello'`)
		r.Until("the focus on the new row", onRow("Made by hand"))
	})
}

// TestFirstItemComesByItself fills the list while the person types above it, while the focus is on the empty state, and after they left that.
func TestFirstItemComesByItself(t *testing.T) {
	both(t, func(t *testing.T, r *rig, page string) {
		r.Until("the focus on the button", onButton("New"))
		r.ReachBack("Add one soon")
		r.Press("Enter")
		r.ReachBack("Say")
		r.Type("half a ")
		if r.Shows("Came by itself") {
			t.Fatal("The item was there before the person typed.")
		}
		r.See("Came by itself")
		r.still()
		r.Type("thought")
		r.Until("the text where the person typed it", `document.activeElement === `+said+` && `+said+`.value === 'half a thought'`)

		r.Reach("Came by itself")
		r.Press("Delete")
		r.Until("the focus on the button", onButton("New"))
		r.ReachBack("Add one soon")
		r.Press("Enter")
		r.Reach("New")
		r.See("Came by itself")
		r.Until("the focus on the row that came", onRow("Came by itself"))

		// Who pressed the pointer on nothing left the button, so the focus stays away.
		r.Press("Delete")
		r.Until("the focus on the button", onButton("New"))
		r.ReachBack("Add one soon")
		r.Press("Enter")
		r.Reach("New")
		r.Click(".page:not([hidden]) .ph h1")
		r.Until("the focus nowhere", `document.activeElement === document.body`)
		r.See("Came by itself")
		r.still()
		r.Until("the focus still nowhere", `document.activeElement === document.body`)
	})
}

// TestLastItemRemoved takes the only item away from its row and from its detail, and makes one in a dialog of the empty state.
func TestLastItemRemoved(t *testing.T) {
	both(t, func(t *testing.T, r *rig, page string) {
		r.Until("the focus on the button", onButton("New"))
		r.Press("n")
		r.Until("the focus on the row", onRow("Made by hand"))
		r.Press("Delete")
		r.See("None")
		r.Until("the focus on the button", onButton("New"))

		r.Press("q")
		r.Until("the dialog", inDialog)
		r.Type("Ada")
		r.Press("Enter")
		r.Until("no dialog", "!"+inDialog)
		r.Until("the focus on the row of the dialog", onRow("Ada"))
		if page == "empty-list" {
			r.Reach("Take it away")
			r.Press("Enter")
			r.Until("the focus on the button", onButton("New"))
		}
	})
}

// TestHeldKeyStaysWithTheButton keeps Enter down on the button that makes the first item. Enter on the row that takes its place runs a command.
func TestHeldKeyStaysWithTheButton(t *testing.T) {
	both(t, func(t *testing.T, r *rig, page string) {
		r.Until("the focus on the button", onButton("New"))
		r.holding("Enter", 6)
		r.Until("the focus on the row", onRow("Made by hand"))
		r.See("Renamed 0 times.")
		r.Press("Enter")
		r.See("Renamed 1 times.")
	})
}

// TestLateListTakesTheFocus opens pages whose list comes later than a field below it that wants the focus too.
func TestLateListTakesTheFocus(t *testing.T) {
	for _, page := range []string{"late-list", "late-offer", "late-read"} {
		t.Run(page, func(t *testing.T) {
			r := open(t, options{Fixtures: true, Path: "board"})
			r.See("The board is here.")
			r.Press("Escape")
			r.Eval(`window.went = []; document.addEventListener('focusin', (e) => { went.push(e.target.getAttribute('aria-label') ?? e.target.labels?.[0]?.innerText ?? e.target.innerText) })`, nil)
			r.Visit(page)
			r.Until("the page", `document.querySelector('.page[data-page=`+page+`]:not([hidden])')`)
			if r.Shows("The late one") {
				t.Fatal("The list was there at once.")
			}
			r.See("The late one")
			r.Until("the focus on the list", onRow("The late one"))
			r.still()
			r.Until("the focus still on the list, and never on the field", onRow("The late one")+` && !went.some((x) => x.includes('Below'))`)
		})
	}
}
