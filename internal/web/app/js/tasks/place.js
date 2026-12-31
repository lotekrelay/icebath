// The Tasks place: the board the agents work from, the projects they work in, the worktrees, and what conversations go on for.

import { boardPage } from './board.js'
import { waitingCards } from './desk.js'
import { goalsPage } from './goals.js'
import { projectsPage } from './projects.js'
import { worktreesPage } from './worktrees.js'

/** @type {import('../shell/registry.js').Place} */
export const tasks = {
  id: 'tasks', title: 'Tasks', letter: 't',
  count: waitingCards,
  pages: [
    {
      id: 'board', title: 'Board', aliases: ['kanban', 'cards', 'tasks', 'swarm', 'workers', 'dispatch'], targets: ['kanban'], areas: ['kanban', 'kanban_dispatch', 'kanban_health', 'auxiliary.triage_specifier', 'auxiliary.kanban_decomposer', 'auxiliary.kanban_estimator'], services: ['icebath.plugins.kanban.v1.KanbanService'],
      setting: (key) => ({ more: { view: 'settings', setting: key } }), count: waitingCards, view: boardPage,
    },
    {
      id: 'projects', title: 'Projects', aliases: ['folders', 'repositories', 'build', 'test', 'verify', 'recipe'], targets: ['project', 'verify'], areas: ['projects', 'tools.verify'],
      services: ['icebath.plugins.projects.v1.ProjectService', 'icebath.plugins.verify.v1.VerifyService'],
      open: (argument, target) => ({ item: argument, more: { part: target === 'verify' ? 'check' : '' } }), view: projectsPage,
    },
    {
      id: 'worktrees', title: 'Worktrees', aliases: ['git', 'branches', 'checkout', 'archive'], targets: ['worktree'], areas: ['tools.worktrees'], services: ['icebath.plugins.worktrees.v1.WorktreeService'],
      open: (argument) => (/[\\/]/.test(argument) ? { more: { folder: argument } } : { item: argument }), view: worktreesPage,
    },
    { id: 'goals', title: 'Goals', aliases: ['goal', 'gates', 'subgoals', 'judge'], targets: ['goal'], areas: ['agent.goals', 'auxiliary.goal_judge'], view: goalsPage },
  ],
}
