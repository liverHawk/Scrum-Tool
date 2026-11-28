import { IssuePriority, IssueType } from '../../gen/jira/v1/common_pb';

export const TYPE_META: Record<number, { icon: string; label: string; color: string }> = {
  [IssueType.EPIC]: { icon: 'bolt', label: 'Epic', color: '#7c3aed' },
  [IssueType.STORY]: { icon: 'bookmark', label: 'Story', color: '#16a34a' },
  [IssueType.TASK]: { icon: 'check_box', label: 'Task', color: '#2563eb' },
  [IssueType.BUG]: { icon: 'bug_report', label: 'Bug', color: '#dc2626' },
  [IssueType.SUBTASK]: { icon: 'subdirectory_arrow_right', label: 'Subtask', color: '#64748b' },
};

export const PRIORITY_META: Record<number, { icon: string; label: string; color: string }> = {
  [IssuePriority.LOWEST]: { icon: 'keyboard_double_arrow_down', label: 'Lowest', color: '#2563eb' },
  [IssuePriority.LOW]: { icon: 'keyboard_arrow_down', label: 'Low', color: '#0ea5e9' },
  [IssuePriority.MEDIUM]: { icon: 'drag_handle', label: 'Medium', color: '#d97706' },
  [IssuePriority.HIGH]: { icon: 'keyboard_arrow_up', label: 'High', color: '#ea580c' },
  [IssuePriority.HIGHEST]: { icon: 'keyboard_double_arrow_up', label: 'Highest', color: '#dc2626' },
};

export const ISSUE_TYPES = [IssueType.STORY, IssueType.TASK, IssueType.BUG, IssueType.EPIC, IssueType.SUBTASK];
export const PRIORITIES = [
  IssuePriority.HIGHEST, IssuePriority.HIGH, IssuePriority.MEDIUM, IssuePriority.LOW, IssuePriority.LOWEST,
];
export const FIBONACCI = [0, 1, 2, 3, 5, 8, 13, 21];

/** Readable text color (black/white) for a hex background such as a label color. */
export function contrastText(hex: string): string {
  const m = /^#?([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i.exec(hex);
  if (!m) return '#fff';
  const [r, g, b] = [m[1], m[2], m[3]].map((h) => parseInt(h, 16));
  return (r * 299 + g * 587 + b * 114) / 1000 > 150 ? '#111' : '#fff';
}
