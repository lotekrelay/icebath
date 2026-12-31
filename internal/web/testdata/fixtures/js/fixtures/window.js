// Tells the test the name of the window a page is, from inside the page.
import { here } from '../link/here.js'

dispatchEvent(new CustomEvent('named', { detail: here.window }))
