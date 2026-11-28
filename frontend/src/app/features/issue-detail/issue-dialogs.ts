import { Injectable, inject } from '@angular/core';
import { MatDialog } from '@angular/material/dialog';

/** Opens the issue detail dialog; resolves to true when anything changed so callers can reload. */
@Injectable({ providedIn: 'root' })
export class IssueDialogs {
  private readonly dialog = inject(MatDialog);

  async open(issueId: string): Promise<boolean> {
    const { IssueDialog } = await import('./issue-dialog');
    const ref = this.dialog.open(IssueDialog, { data: { issueId }, width: '896px', maxWidth: '96vw', maxHeight: '92vh', autoFocus: false, panelClass: 'figma-dialog' });
    return (await ref.afterClosed().toPromise()) === true;
  }

  async create(init: { type?: number; sprintId?: string; statusId?: string; epicId?: string }): Promise<boolean> {
    const { CreateIssueDialog } = await import('./create-issue-dialog');
    const ref = this.dialog.open(CreateIssueDialog, { data: init, width: '512px', maxWidth: '96vw', panelClass: 'figma-dialog' });
    return (await ref.afterClosed().toPromise()) === true;
  }
}
