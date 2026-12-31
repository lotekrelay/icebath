// The page Meetings: the bot in Google Meet, the summaries of Teams meetings, and the settings of both.

import { tabs } from '../../ui/fields.js'
import { settingsTab } from '../parts.js'
import { frame } from '../side.js'
import { meet } from './meet.js'
import { teams } from './teams.js'

/** @param {import('../../shell/registry.js').Visit} visit */
export function meetingsPage(visit) {
  return frame(visit, {
    about: 'What was said in calls, written down and summed up',
    main: tabs({ label: 'About meetings', value: visit.param('tab', 'meet'), options: () => [
      { value: 'meet', title: 'Google Meet', view: () => meet(visit) }, { value: 'teams', title: 'Microsoft Teams', view: () => teams(visit) }, settingsTab(visit)] }),
  })
}
