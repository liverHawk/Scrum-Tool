# 自分用スクラム対応Jira 実装計画

[jira-mock](file:///home/hawkyofkn5365/jira-mock) に、Google技術スタックを中心とした本格的なスクラム対応Jiraクローンを構築します。ローカルでは SQLite でワンコマンド起動でき、将来的には Google Cloud Run + Cloud SQL (PostgreSQL) へそのままデプロイできる設計とします。

## User Review Required

> [!IMPORTANT]
> **認証と外部APIキー（Google OAuth / Gemini API）のローカル動作方針**
> - **ローカル開発時の即座の動作保証**: `GOOGLE_CLIENT_ID` / `GOOGLE_CLIENT_SECRET` が未設定でも、**メール＋パスワードのシンプル認証**（およびシード済みのデモアカウント）で即座にログイン・利用可能です。環境変数を設定するとログイン画面に「Googleでログイン」ボタンが自動的に有効化されます。
> - **Gemini AI機能**: `GEMINI_API_KEY` が設定されている場合は Go公式 SDK (`google.golang.org/genai`, デフォルトモデル `gemini-2.5-flash`) を使ってストーリー分解・見積もり提案・KPT要約を実行します。未設定時はUI上に設定案内を表示し、他の全機能は問題なく動作します。

> [!NOTE]
> **SQLite → Cloud SQL (PostgreSQL) 移行設計**
> - ローカルでは CGO 不要の純Go SQLiteドライバ (`modernc.org/sqlite`) を使用し、バイナリ単体・軽量コンテナで動作させます。
> - SQLクエリ層に方言リバインド (`?` → `$1`) とドライバ抽象化を導入し、`DATABASE_URL` の切り替えだけで PostgreSQL (Cloud SQL) へ移行しやすい構成にします。

---

## System Architecture

```mermaid
flowchart LR
    subgraph Browser["Frontend (Angular + Material 3)"]
        UI["Board / Backlog / Roadmap\nReports / Retro / Settings"]
        CDK["Angular CDK Drag & Drop"]
        Charts["Chart.js (Burndown / Velocity)"]
        Client["@connectrpc/connect-web"]
    end

    subgraph Server["Backend (Go + ConnectRPC)"]
        AuthMW["Auth Middleware\n(Session Cookie / OAuth2)"]
        RPC["ConnectRPC Handlers\n(Auth / Project / Issue / Sprint\nReport / Retro / AI)"]
        Repo["Repository Layer\n(database/sql + Migrations)"]
        Gemini["Gemini Client\n(google.golang.org/genai)"]
    end

    subgraph Storage["Data & External APIs"]
        SQLite[("SQLite (Local)\n→ Cloud SQL PostgreSQL (Cloud)")]
        GoogleOAuth["Google OAuth 2.0"]
        GeminiAPI["Gemini API"]
    end

    UI --> Client
    Client -->|"ConnectRPC (JSON/Protobuf over HTTP)"| AuthMW
    AuthMW --> RPC
    RPC --> Repo --> SQLite
    RPC --> Gemini --> GeminiAPI
    AuthMW -.->|"OAuth Redirect"| GoogleOAuth
```

---

## Proposed Changes

プロジェクトは [jira-mock](file:///home/hawkyofkn5365/jira-mock) 配下にモノレポ構成で作成します。

### 1. Protobuf & Codegen Layer (`proto/`)

Go サーバーと Angular クライアント間で型を完全共有するため、Protobuf 定義を単一の信頼できる情報源（Single Source of Truth）とします。環境導入済みの `protoc` (`3.21.12`) + `protoc-gen-go` + `protoc-gen-connect-go` + `@bufbuild/protoc-gen-es` を `Makefile` から一括実行します。

#### [NEW] [Makefile](file:///home/hawkyofkn5365/jira-mock/Makefile)
- `make proto`: Go (`backend/gen/`) および TypeScript (`frontend/src/gen/`) コード生成
- `make dev-backend` / `make dev-frontend`: ローカル開発サーバー起動
- `make test`: Go ユニット/統合テスト + Angular ビルド検証

#### [NEW] `proto/jira/v1/*.proto`
サービスごとに 1 ファイル（`auth` / `project` / `issue` / `sprint` / `report` / `retro` / `ai`）と、共通の enum・モデルを置く `common.proto` に分けています（パッケージはすべて `jira.v1`）。以下の 7 サービスとメッセージ型を定義します:
1. **`AuthService`**: `Register`, `Login`, `Logout`, `GetMe`, `GetAuthConfig`
2. **`ProjectService`**: `ListProjects`, `GetProject`, `CreateProject`, `UpdateProject`, `DeleteProject`, `ListStatuses`, `CreateStatus`, `UpdateStatus`, `ReorderStatuses`, `DeleteStatus`, `ListLabels`, `CreateLabel`, `DeleteLabel`
3. **`IssueService`**: `ListIssues`, `GetIssue`, `CreateIssue`, `UpdateIssue`, `DeleteIssue`, `MoveIssue`（ステータス・スプリント・並び順の一括更新）, `AddComment`, `DeleteComment`, `CreateIssueLink`, `DeleteIssueLink`
4. **`SprintService`**: `ListSprints`, `CreateSprint`, `UpdateSprint`, `StartSprint`, `CompleteSprint`（未完了Issueの移動先指定: バックログ / 次スプリント）, `DeleteSprint`
5. **`ReportService`**: `GetBurndownReport`, `GetVelocityReport`, `GetEpicRoadmap`
6. **`RetroService`**: `ListRetroItems`, `CreateRetroItem`, `UpdateRetroItem`, `DeleteRetroItem`, `VoteRetroItem`
7. **`AiService`**: `GetAiStatus`, `BreakdownStory`, `EstimateStoryPoints`, `SummarizeRetro`

---

### 2. Database Schema & Migrations (`backend/internal/db/`)

#### [NEW] [001_initial.sql](file:///home/hawkyofkn5365/jira-mock/backend/internal/db/migrations/001_initial.sql)
主要テーブル設計:

```mermaid
erDiagram
    users ||--o{ sessions : has
    users ||--o{ projects : owns
    projects ||--o{ workflow_statuses : defines
    projects ||--o{ sprints : contains
    projects ||--o{ issues : contains
    projects ||--o{ labels : defines
    sprints ||--o{ issues : includes
    sprints ||--o{ retro_items : has
    issues ||--o{ issues : "epic_id / parent_id"
    issues ||--o{ issue_labels : tagged
    labels ||--o{ issue_labels : applied
    issues ||--o{ issue_links : "source / target"
    issues ||--o{ comments : has
    issues ||--o{ issue_history : tracks
```

- **`projects`**: `issue_seq` カウンタを持ち、`PROJ-1`, `PROJ-2` ... をトランザクション内で安全に採番
- **`workflow_statuses`**: `category` (`TODO` / `IN_PROGRESS` / `DONE`) を保持。カスタムステータスを追加・改名しても、バーンダウンチャートやベロシティ算出は `category = 'DONE'` を基準に正確に動作
- **`sprints`**: `status` (`FUTURE` / `ACTIVE` / `CLOSED`), `start_date`, `end_date`, `committed_points`, `completed_points`
- **`issues`**: `type` (`EPIC` / `STORY` / `TASK` / `BUG` / `SUBTASK`), `epic_id`, `parent_id`, `sprint_id`, `status_id`, `priority`, `story_points`, `rank` (REAL), `start_date`, `due_date`, `description` (Markdown)
- **`issue_history`**: ステータス・スプリント・ストーリーポイント・優先度・担当者の変更を自動記録。バーンダウンチャートの日次残ポイント再構築のソースとしても利用
- **`issue_links`**: `source_issue_id`, `target_issue_id`, `link_type` (`BLOCKS` / `RELATES_TO` / `DUPLICATES`) ※逆方向の `BLOCKED_BY` はクエリ時に自動展開
- **`retro_items`**: `sprint_id`, `category` (`KEEP` / `PROBLEM` / `TRY`), `content`, `votes`

#### [NEW] [db.go](file:///home/hawkyofkn5365/jira-mock/backend/internal/db/db.go)
- `modernc.org/sqlite` 接続・WALモード・外部キー制約有効化・`embed.FS` マイグレーション自動実行
- 初回空DB時にサンプルスクラムデータ（デモユーザー、サンプルプロジェクト、過去スプリント2件＋アクティブスプリント1件＋計画中スプリント1件、エピック3件、ストーリー/タスク/バグ/サブタスク、変更履歴、KPTレトロ項目）を投入する `seed.go`

---

### 3. Go Backend (`backend/`)

#### [NEW] [cmd/server/main.go](file:///home/hawkyofkn5365/jira-mock/backend/cmd/server/main.go)
- Go 1.27 `net/http` + `golang.org/x/net/http2/h2c` で ConnectRPC サービスと OAuth HTTP エンドポイントをマウント
- CORS 設定（ローカル開発時の `localhost:4200` 許可）および本番ビルド時の Angular 静的ファイル配信対応（単一コンテナで Cloud Run デプロイ可能）

#### [NEW] `backend/internal/auth/`
- `password.go`: `golang.org/x/crypto/bcrypt` によるパスワードハッシュ
- `session.go`: HTTP-Only Cookie + Bearer Token 両対応の認証インターセプタ (`connect.UnaryInterceptorFunc`)
- `google_oauth.go`: `/auth/google/login` と `/auth/google/callback` ハンドラ（`GOOGLE_CLIENT_ID` / `GOOGLE_CLIENT_SECRET` 設定時に有効化）

#### [NEW] `backend/internal/service/`
- `auth_service.go`, `project_service.go`, `issue_service.go`, `sprint_service.go`, `report_service.go`, `retro_service.go`, `ai_service.go`
- **バーンダウン計算 (`report_service.go`)**: スプリントの `start_date` 〜 `end_date` の各日について、対象スプリント所属Issueの `issue_history` から「その日終了時点で `DONE` カテゴリにないストーリーポイント合計」を算出し、理想線（初日総ポイント → 最終日 0）と並べて返却
- **ベロシティ計算 (`report_service.go`)**: 完了済み＆進行中スプリントの `committed_points` vs `completed_points` を返却
- **エピックロードマップ (`report_service.go`)**: 各エピックの `start_date` / `due_date`、配下Issue数・完了数、総ストーリーポイント・完了ポイントを集計して返却
- **Gemini AI (`ai_service.go`)**: `google.golang.org/genai` の Structured Output (JSON Schema) を用いて、安定した構造化レスポンス（サブタスク候補配列・推奨フィボナッチポイント＋理由・KPT要約＋次スプリントアクション）を返却

---

### 4. Angular + Material 3 Frontend (`frontend/`)

Angular CLI で最新の Standalone + Signals 構成を生成し、`@angular/material` (Material 3 テーマ、ライト/ダーク切替対応) と `@angular/cdk/drag-drop`、`@connectrpc/connect-web`、`marked` + `dompurify`、`chart.js` を導入します。

#### [NEW] `frontend/src/app/core/`
- `rpc.service.ts`: `createConnectTransport`（`credentials: 'include'`）で各 ConnectRPC クライアントを提供
- `auth.store.ts`: Angular Signals ベースの認証状態管理 + `authGuard`
- `project.store.ts`: 現在選択中プロジェクト・カスタムステータス・ラベルのリアクティブ状態管理
- `theme.service.ts`: Material 3 ライト/ダークテーマ切替（`localStorage` 永続化）

#### [NEW] `frontend/src/app/features/`
- `auth/`: ログイン・新規登録画面（Google OAuth 有効時は「Googleでログイン」ボタン表示）
- `shell/`: Material 3 `mat-sidenav-container`（プロジェクト切替、ボード、バックログ、ロードマップ、レポート、レトロ、プロジェクト設定）＋ 上部ツールバー（グローバル検索、Issueクイック作成ボタン、テーマ切替、ユーザーメニュー）
- `board/`: **アクティブスプリントボード** — カスタムステータス列への CDK Drag & Drop（楽観的UI更新）、カード表示（キー・種別アイコン・タイトル・優先度・ストーリーポイント・エピックチップ・ラベル）、クイックフィルタ（エピック・種別・優先度・テキスト検索）
- `backlog/`: **バックログ & スプリント計画** — エピックサイドパネル、アクティブ/計画中スプリントとバックログ間の CDK Drag & Drop、ストーリーポイント合計表示、スプリント作成・開始・完了ダイアログ（未完了Issueの移動先選択付き）
- `issue-detail/`: **Issue詳細ダイアログ/ドロワー** — Markdown編集/プレビュー切替、ステータス/優先度/ポイント/エピック/スプリント/担当者/期日編集、サブタスク一覧（インライン追加・完了切替）、依存関係リンク（`Blocks` / `Blocked by` / `Relates to` / `Duplicates`）、コメント、変更履歴タイムライン、**Gemini AIボタン**（「AIでサブタスク分解」「AIで見積もり提案」）
- `roadmap/`: **エピックロードマップ（タイムラインビュー）** — 週/月単位のタイムライン上にエピック期間バーと進捗率・子Issue展開を表示
- `reports/`: **レポート画面** — Chart.js によるバーンダウンチャート（スプリント切替）＆ ベロシティチャート
- `retro/`: **レトロスペクティブ画面** — スプリント別の Keep / Problem / Try 3カラムボード、投票機能、**Gemini AIボタン**（「AIで振り返り要約＆アクション提案」）
- `settings/`: **プロジェクト設定** — ワークフローステータスの追加・名称/色/カテゴリ変更・ドラッグ並び替え、ラベル管理

---

### 5. Cloud Run Ready Packaging

#### [NEW] [Dockerfile](file:///home/hawkyofkn5365/jira-mock/Dockerfile)
- マルチステージビルド（Stage 1: Angular ビルド、Stage 2: Go バイナリビルド、Stage 3: 軽量ランタイムイメージ）
- `PORT` 環境変数対応で Google Cloud Run にそのままデプロイ可能

#### [NEW] [README.md](file:///home/hawkyofkn5365/jira-mock/README.md)
- ローカル起動手順、デモアカウント情報、環境変数一覧（`DATABASE_URL`, `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GEMINI_API_KEY`）、Cloud Run デプロイ手順

---

## Verification Plan

### Automated Tests
1. **Protobuf コード生成検証**:
   ```bash
   make proto
   ```
2. **Go バックエンド ユニット & 統合テスト**:
   ```bash
   cd backend && go test -v ./...
   ```
   - SQLite インメモリDBを用いたリポジトリ & ConnectRPC ハンドラ統合テスト:
     - ユーザー登録・ログイン・認証ミドルウェア
     - プロジェクト作成・カスタムステータス管理・`PROJ-N` 連番採番
     - Issue 4階層（Epic → Story → Subtask）・依存関係リンク・変更履歴自動記録
     - スプリント開始・完了時の未完了Issue自動移動（バックログ / 次スプリント）
     - バーンダウンチャート計算・ベロシティ計算・エピックロードマップ集計
     - Gemini AI 未設定時のグレースフル応答
3. **Angular フロントエンド ビルド & 型検証**:
   ```bash
   cd frontend && npm run build
   ```

### Manual Verification
1. ローカルでバックエンド (`:8080`) とフロントエンド (`:4200`) を起動し、デモユーザーでログイン
2. バックログ画面でスプリント作成・Issueのドラッグ＆ドロップ・スプリント開始を確認
3. アクティブスプリントボードでステータス列間のドラッグ＆ドロップを行い、Issue詳細の変更履歴とバーンダウンチャートに反映されることを確認
4. Issue詳細画面で Markdown プレビュー、サブタスク追加、依存関係リンク作成、コメント投稿を確認
5. エピックロードマップ・ベロシティチャート・KPTレトロスペクティブ画面の表示と操作を確認
6. Gemini AI ボタンの動作（APIキー未設定時の案内表示、または設定時の提案生成）を確認
7. プロジェクト設定でカスタムステータスを追加・並び替えし、ボード列へ即時反映されることを確認
