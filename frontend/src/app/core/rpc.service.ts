import { Injectable } from '@angular/core';
import { Client, ConnectError, createClient } from '@connectrpc/connect';
import { createConnectTransport } from '@connectrpc/connect-web';
import { AiService } from '../../gen/jira/v1/ai_pb';
import { AuthService } from '../../gen/jira/v1/auth_pb';
import { IssueService } from '../../gen/jira/v1/issue_pb';
import { ProjectService } from '../../gen/jira/v1/project_pb';
import { ReportService } from '../../gen/jira/v1/report_pb';
import { RetroService } from '../../gen/jira/v1/retro_pb';
import { SprintService } from '../../gen/jira/v1/sprint_pb';

/** Human-readable message for any thrown value (ConnectError carries the server's message). */
export function errorMessage(e: unknown): string {
  if (e instanceof ConnectError) return e.rawMessage || e.message;
  return e instanceof Error ? e.message : String(e);
}

/**
 * ConnectRPC clients. Requests go to the same origin: in dev the Angular proxy
 * (proxy.conf.json) forwards them to the Go server, and in production the Go server
 * serves the app itself, so the session cookie never crosses origins.
 */
@Injectable({ providedIn: 'root' })
export class Rpc {
  private readonly transport = createConnectTransport({
    baseUrl: window.location.origin,
    fetch: (input, init) => fetch(input, { ...init, credentials: 'include' }),
  });

  readonly auth: Client<typeof AuthService> = createClient(AuthService, this.transport);
  readonly project: Client<typeof ProjectService> = createClient(ProjectService, this.transport);
  readonly issue: Client<typeof IssueService> = createClient(IssueService, this.transport);
  readonly sprint: Client<typeof SprintService> = createClient(SprintService, this.transport);
  readonly report: Client<typeof ReportService> = createClient(ReportService, this.transport);
  readonly retro: Client<typeof RetroService> = createClient(RetroService, this.transport);
  readonly ai: Client<typeof AiService> = createClient(AiService, this.transport);
}
