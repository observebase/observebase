package surface

type rule struct{ title, why string }

var notBuilt = &rule{title: "Planned"}

var partly = map[string]*rule{"PATCH /agents/{id}": a2aAdminOnly}

var (
	noDelete = &rule{
		title: "Deletes and the trash",
		why:   "No MCP tool deletes anything, and none lists, restores from or empties the trash. A person does, in the web app or with the CLI.",
	}
	knowledgeByPeople = &rule{
		title: "Writing to the knowledge base",
		why:   "Agents read knowledge at the start of a run, so a person merges every entry and every change. An agent suggests them with `suggest_knowledge`.",
	}
	adminHumanOnly = &rule{
		title: "Administration",
		why:   "Users, invites, user groups, service accounts, connected MCP clients, folder permissions, datasource and MCP source settings, outbound domains, provisioning, scheduled jobs and the audit export are for people. An Admin works on them in the web app or with the CLI.",
	}
	browserOnlyRoutes = &rule{
		title: "Kept in the browser",
		why:   "These make or change a credential, a grant, a role or a security setting, or call another system for the person. They refuse a service-account key, and the CLI sign-in of `observebase login --browser` too, with or without `--write`.",
	}
	keysCannotManageKeys = &rule{
		title: "Service accounts and their keys",
		why:   "A key cannot manage keys or the accounts that hold them, whatever its role, and the CLI sign-in of `observebase login --browser` only reads the accounts. An Admin does the rest in the web app.",
	}
	usersDecisions = &rule{
		title: "Access decisions",
		why:   "Connecting an MCP client or a Grafana, and asking for or deciding read access to a datasource, are decisions of a signed-in user.",
	}
	installSuperusersOnly = &rule{
		title: "The whole server",
		why:   "Only a Superuser manages workspaces, their members and other Superusers, or reads the audit trail of the server.",
	}
	licenseSuperuserOnly = &rule{
		title: "The Enterprise license",
		why:   "Only a Superuser signed in with a browser loads an Enterprise license, and no agent or MCP tool reads it.",
	}
	auditRecordPeopleOnly = &rule{
		title: "The signed audit record",
		why:   "People read and check it in the browser or through the API, and the `observebase-ee audit verify` command checks it beside the database, so the check needs no trust in the running server.",
	}
	settingsAdminOnly = &rule{
		title: "Workspace settings",
		why:   "Workspace settings and limits are an Admin's decision.",
	}
	providersAdminOnly = &rule{
		title: "Model providers",
		why:   "Only an Admin adds, changes or removes a model provider, and no tool reads its address or key.",
	}
	webhooksAdminOnly = &rule{
		title: "Webhooks",
		why:   "Only an Admin reads and manages webhooks.",
	}
	notificationsAdminOnly = &rule{
		title: "Notifications",
		why:   "Only an Admin sets the mail server and reads who was notified.",
	}
	mcpSources = &rule{
		title: "MCP sources",
		why:   "Only an Admin registers, changes and approves the MCP servers that agents may call.",
	}
	a2aAdminOnly = &rule{
		title: "A2A agents",
		why:   "Only an Admin adds, changes or removes an A2A agent, and that includes how long runs wait for it.",
	}
	adminPausesAll = &rule{
		title: "Pausing every custom agent",
		why:   "Only an Admin pauses or resumes every custom agent at once.",
	}
	rotationAdminOnly = &rule{
		title: "Secret key rotation",
		why:   "Only an Admin rotates the secret key of a workspace.",
	}
	draftsRequesterOnly = &rule{
		title: "Drafts of a run",
		why:   "Only the person who asked for a run saves or discards its draft.",
	}
	draftsEndWithCall = &rule{
		title: "Drafts of a query or a custom agent",
		why:   "A tool call that asks for a draft waits for it, so ending the call cancels the draft and no tool needs to.",
	}
	cliSignInUsers = &rule{
		title: "CLI sign-in",
		why:   "A person signs the CLI in, in their own browser, and only they see where they are signed in.",
	}
	preferencesOwn = &rule{
		title: "Time zone and model choice",
		why:   "A person sets their own time zone and picks their own model, in the web app. A service-account key has neither, and no agent, MCP tool or CLI command changes them.",
	}
	browserSessionsOwn = &rule{
		title: "Browser sessions",
		why:   "A person lists and ends their own browser sessions, in their signed-in browser.",
	}
	browserBound = &rule{
		title: "Approving an MCP client",
		why:   "A connection request is answered only in the browser that started it.",
	}
	authOutside = &rule{
		title: "Browser sign-in",
		why:   "The browser calls these to sign a person in and out.",
	}
	browserAssets = &rule{
		title: "Images and maps",
		why:   "The web app loads the images and map files of a panel through these.",
	}
	publicRoutes = &rule{
		title: "Public links",
		why:   "Anyone who has a public link opens it without signing in, so no tool or command stands for it.",
	}
	alertSenders = &rule{
		title: "Reporting alerts",
		why:   "The monitoring tool that raises an alert sends it, with the key of a service account. No agent tool or CLI command raises one.",
	}
	actionDecisions = &rule{
		title: "Approving an action",
		why:   "A user approves or rejects an action in the browser, where they see the exact call. No agent, key, MCP tool or CLI command decides on one, or changes which approvals it needs.",
	}
	viewsUsersOnly = &rule{
		title: "Dashboard views",
		why:   "Only a person opening a dashboard counts as a view.",
	}
)

var humanOnly = []*rule{
	noDelete, knowledgeByPeople, adminHumanOnly, browserOnlyRoutes, keysCannotManageKeys, usersDecisions, installSuperusersOnly, licenseSuperuserOnly, auditRecordPeopleOnly, settingsAdminOnly, providersAdminOnly, webhooksAdminOnly, notificationsAdminOnly, mcpSources, a2aAdminOnly, adminPausesAll, rotationAdminOnly, draftsRequesterOnly, draftsEndWithCall, cliSignInUsers, preferencesOwn, browserSessionsOwn, browserBound, authOutside, browserAssets, publicRoutes, alertSenders, viewsUsersOnly, actionDecisions,
}

type missing struct{ mcp, cli *rule }

var exceptions = map[string]missing{
	"DELETE /annotations/{id}":                                        {mcp: noDelete},
	"GET /action-approval-rules":                                      {mcp: actionDecisions, cli: actionDecisions},
	"PUT /action-approval-rules":                                      {mcp: actionDecisions, cli: actionDecisions},
	"GET /action-requests":                                            {mcp: notBuilt, cli: notBuilt},
	"GET /action-requests/{id}":                                       {cli: notBuilt},
	"POST /action-requests/{id}/approve":                              {mcp: actionDecisions, cli: actionDecisions},
	"POST /action-requests/{id}/reject":                               {mcp: actionDecisions, cli: actionDecisions},
	"POST /alerts":                                                    {mcp: alertSenders, cli: alertSenders},
	"DELETE /alert-rules/{id}":                                        {mcp: noDelete, cli: notBuilt},
	"GET /alert-rules":                                                {cli: notBuilt},
	"GET /alert-rules/{id}":                                           {mcp: notBuilt, cli: notBuilt},
	"PATCH /alert-rules/{id}":                                         {mcp: notBuilt, cli: notBuilt},
	"POST /alert-rules":                                               {mcp: notBuilt, cli: notBuilt},
	"DELETE /blocks/{id}":                                             {mcp: noDelete},
	"POST /chats/{id}/archive":                                        {mcp: noDelete},
	"DELETE /chats/{id}/queued-turn":                                  {mcp: noDelete, cli: notBuilt},
	"DELETE /drafts/{id}":                                             {mcp: draftsEndWithCall},
	"DELETE /runs/{id}/build":                                         {mcp: draftsRequesterOnly, cli: notBuilt},
	"DELETE /dashboards/{id}":                                         {mcp: noDelete},
	"DELETE /trash/{kind}/{id}":                                       {mcp: noDelete},
	"DELETE /services/{id}":                                           {mcp: noDelete},
	"GET /services/owners":                                            {mcp: notBuilt},
	"GET /trash":                                                      {mcp: noDelete},
	"POST /dashboards/{id}/restore":                                   {mcp: noDelete},
	"POST /observations/{id}/restore":                                 {mcp: noDelete},
	"POST /observations/{id}/rcas/{revision}/restore":                 {mcp: noDelete},
	"DELETE /dashboards/{id}/public-links/{link_id}":                  {mcp: noDelete},
	"PATCH /dashboards/{id}/public-links/{link_id}":                   {mcp: notBuilt},
	"PATCH /observations/{id}/public-links/{link_id}":                 {mcp: notBuilt},
	"POST /observations/{id}/postmortem-draft":                        {mcp: notBuilt, cli: notBuilt},
	"DELETE /dashboards/{id}/star":                                    {cli: notBuilt},
	"DELETE /datasource-access-requests/{id}":                         {mcp: usersDecisions, cli: usersDecisions},
	"DELETE /datasources/{uid}":                                       {mcp: noDelete},
	"DELETE /folders/{id}":                                            {mcp: noDelete},
	"DELETE /grafana/{id}":                                            {mcp: usersDecisions, cli: usersDecisions},
	"DELETE /grants/{id}":                                             {mcp: usersDecisions, cli: usersDecisions},
	"DELETE /install-superusers/{id}":                                 {mcp: installSuperusersOnly},
	"DELETE /invites/{id}":                                            {mcp: noDelete},
	"DELETE /mcp-sources/{uid}":                                       {mcp: mcpSources},
	"DELETE /model-providers/{id}":                                    {mcp: providersAdminOnly},
	"DELETE /me/cli-sessions/{id}":                                    {mcp: cliSignInUsers},
	"DELETE /me/sessions":                                             {mcp: browserSessionsOwn, cli: browserSessionsOwn},
	"DELETE /me/sessions/{id}":                                        {mcp: browserSessionsOwn, cli: browserSessionsOwn},
	"DELETE /me/grants/{id}":                                          {mcp: usersDecisions, cli: usersDecisions},
	"DELETE /me/home-dashboard":                                       {cli: notBuilt},
	"DELETE /messages/{id}":                                           {mcp: noDelete},
	"DELETE /observations/{id}":                                       {mcp: noDelete},
	"DELETE /observations/{id}/public-links/{link_id}":                {mcp: noDelete},
	"DELETE /observations/{id}/follow-ups/{follow_up_id}":             {mcp: noDelete, cli: notBuilt},
	"GET /observations/{id}/history":                                  {mcp: notBuilt, cli: notBuilt},
	"POST /observations/{id}/history/restore":                         {mcp: notBuilt, cli: notBuilt},
	"POST /blocks/{id}/restore":                                       {mcp: notBuilt, cli: notBuilt},
	"GET /observations/{id}/follow-ups":                               {mcp: notBuilt, cli: notBuilt},
	"PATCH /observations/{id}/follow-ups/{follow_up_id}":              {mcp: notBuilt, cli: notBuilt},
	"POST /observations/{id}/follow-ups":                              {mcp: notBuilt, cli: notBuilt},
	"DELETE /observations/{id}/rcas/{revision}":                       {mcp: noDelete},
	"DELETE /outbound-domains/{domain}":                               {mcp: noDelete, cli: browserOnlyRoutes},
	"DELETE /prompts/{id}":                                            {mcp: noDelete, cli: notBuilt},
	"DELETE /custom-agents/{id}":                                      {mcp: noDelete},
	"DELETE /custom-agents/{id}/triggers/{trigger_id}":                {mcp: noDelete},
	"DELETE /saved-searches/{id}":                                     {mcp: noDelete},
	"DELETE /service-accounts/{id}":                                   {mcp: noDelete, cli: keysCannotManageKeys},
	"DELETE /service-accounts/{id}/keys/{key_id}":                     {mcp: noDelete, cli: keysCannotManageKeys},
	"DELETE /signals/recent":                                          {mcp: noDelete, cli: notBuilt},
	"DELETE /signals/recent/{id}":                                     {mcp: noDelete, cli: notBuilt},
	"DELETE /teams/{id}":                                              {mcp: noDelete},
	"DELETE /teams/{id}/members/{user_id}":                            {mcp: noDelete},
	"DELETE /users/{id}":                                              {mcp: noDelete},
	"DELETE /users/{id}/membership":                                   {mcp: noDelete, cli: browserOnlyRoutes},
	"DELETE /users/{id}/sessions":                                     {mcp: noDelete},
	"DELETE /mail-server":                                             {mcp: notificationsAdminOnly},
	"GET /mail-server":                                                {mcp: notificationsAdminOnly},
	"GET /notifications":                                              {mcp: notificationsAdminOnly},
	"POST /notifications/test":                                        {mcp: notificationsAdminOnly},
	"PUT /mail-server":                                                {mcp: notificationsAdminOnly},
	"DELETE /webhooks/{id}":                                           {mcp: webhooksAdminOnly},
	"DELETE /workspaces/{id}":                                         {mcp: installSuperusersOnly},
	"DELETE /workspaces/{id}/members/{user_id}":                       {mcp: installSuperusersOnly},
	"GET /agent":                                                      {mcp: notBuilt},
	"GET /agents/connected":                                           {mcp: notBuilt, cli: notBuilt},
	"GET /agents/runs":                                                {mcp: notBuilt, cli: notBuilt},
	"GET /agents/service-accounts":                                    {mcp: notBuilt, cli: notBuilt},
	"GET /agents/working":                                             {mcp: notBuilt, cli: notBuilt},
	"GET /assets/geojson":                                             {mcp: browserAssets, cli: browserAssets},
	"GET /assets/image":                                               {mcp: browserAssets, cli: browserAssets},
	"GET /audit/export":                                               {mcp: adminHumanOnly},
	"GET /auth/callback":                                              {mcp: authOutside, cli: authOutside},
	"GET /auth/cli/authorize":                                         {mcp: cliSignInUsers},
	"GET /auth/cli/requests/{id}":                                     {mcp: cliSignInUsers, cli: cliSignInUsers},
	"GET /auth/login":                                                 {mcp: authOutside, cli: authOutside},
	"GET /auth/sso/login":                                             {mcp: authOutside, cli: authOutside},
	"GET /auth/session":                                               {mcp: authOutside, cli: authOutside},
	"GET /blocks/{id}/data":                                           {mcp: notBuilt, cli: notBuilt},
	"GET /chats/{id}/events":                                          {mcp: notBuilt, cli: notBuilt},
	"GET /chats/{id}/pins":                                            {mcp: notBuilt, cli: notBuilt},
	"GET /chats/{id}/responder":                                       {mcp: notBuilt, cli: notBuilt},
	"GET /dashboards/tags":                                            {mcp: notBuilt},
	"GET /dashboards/{id}/events":                                     {mcp: notBuilt, cli: notBuilt},
	"GET /dashboards/{id}/import":                                     {mcp: notBuilt, cli: notBuilt},
	"GET /dashboards/{id}/revisions":                                  {mcp: notBuilt},
	"GET /dashboards/{id}/revisions/{revision_id}":                    {mcp: notBuilt},
	"GET /dashboards/{id}/suggestions/{suggestion_id}":                {mcp: notBuilt, cli: notBuilt},
	"GET /dashboards/{id}/versions/{version}/panels/{panel_id}/data":  {mcp: notBuilt, cli: notBuilt},
	"GET /dashboards/{id}/versions/{version}/variables/{name}/values": {mcp: notBuilt, cli: notBuilt},
	"DELETE /knowledge/{id}":                                          {mcp: noDelete, cli: notBuilt},
	"GET /knowledge/proposals":                                        {mcp: notBuilt},
	"PATCH /knowledge/{id}":                                           {mcp: knowledgeByPeople, cli: notBuilt},
	"POST /knowledge":                                                 {mcp: knowledgeByPeople, cli: notBuilt},
	"POST /knowledge/proposals":                                       {cli: notBuilt},
	"GET /datasources/{uid}/access-requests":                          {mcp: usersDecisions, cli: usersDecisions},
	"GET /datasources/{uid}/config":                                   {mcp: adminHumanOnly},
	"GET /datasources/{uid}/user-groups":                              {mcp: adminHumanOnly, cli: notBuilt},
	"GET /datasources/{uid}/tail":                                     {mcp: notBuilt},
	"GET /folders/{id}":                                               {mcp: notBuilt, cli: notBuilt},
	"GET /folders/{id}/permissions":                                   {mcp: adminHumanOnly},
	"GET /grafana":                                                    {mcp: usersDecisions, cli: notBuilt},
	"GET /grafana/resolve/{uid}":                                      {mcp: usersDecisions},
	"GET /grafana/syncs":                                              {mcp: usersDecisions, cli: notBuilt},
	"GET /grafana/{id}":                                               {mcp: usersDecisions, cli: notBuilt},
	"GET /grafana/{id}/datasources":                                   {mcp: usersDecisions, cli: notBuilt},
	"GET /grafana/{id}/folders":                                       {mcp: usersDecisions},
	"GET /grafana/{id}/imports/{sync_id}":                             {mcp: usersDecisions},
	"GET /grants":                                                     {mcp: adminHumanOnly, cli: notBuilt},
	"GET /imports":                                                    {mcp: notBuilt, cli: notBuilt},
	"GET /license":                                                    {mcp: licenseSuperuserOnly, cli: notBuilt},
	"GET /audit/checkpoints":                                          {mcp: auditRecordPeopleOnly, cli: auditRecordPeopleOnly},
	"GET /audit/verification":                                         {mcp: auditRecordPeopleOnly, cli: auditRecordPeopleOnly},
	"GET /license/usage":                                              {mcp: licenseSuperuserOnly, cli: notBuilt},
	"GET /install/users":                                              {mcp: installSuperusersOnly},
	"GET /install/audit/events":                                       {mcp: installSuperusersOnly},
	"GET /install/audit/events/{id}":                                  {mcp: installSuperusersOnly},
	"GET /instance":                                                   {mcp: notBuilt},
	"GET /invites":                                                    {mcp: adminHumanOnly},
	"GET /jobs":                                                       {mcp: adminHumanOnly, cli: notBuilt},
	"GET /mcp-sources":                                                {mcp: adminHumanOnly},
	"GET /mcp-sources/{uid}":                                          {mcp: adminHumanOnly},
	"GET /mcp-sources/{uid}/tools":                                    {mcp: adminHumanOnly},
	"GET /me":                                                         {mcp: notBuilt},
	"GET /me/cli-sessions":                                            {mcp: cliSignInUsers},
	"GET /me/grants":                                                  {mcp: notBuilt, cli: notBuilt},
	"GET /me/sessions":                                                {mcp: browserSessionsOwn, cli: browserSessionsOwn},
	"GET /me/workspaces":                                              {mcp: notBuilt},
	"GET /news":                                                       {mcp: notBuilt, cli: notBuilt},
	"GET /oauth/requests/{id}":                                        {mcp: browserBound, cli: browserBound},
	"GET /runs/{id}/build/panels/{panel_id}/data":                     {mcp: notBuilt, cli: notBuilt},
	"GET /runs/{id}/build/variables/{name}/values":                    {mcp: notBuilt, cli: notBuilt},
	"GET /runs/{id}/events":                                           {mcp: notBuilt},
	"GET /runs/{id}/answer/panels/{panel_id}/data":                    {mcp: notBuilt, cli: notBuilt},
	"GET /outbound-domains":                                           {mcp: adminHumanOnly, cli: notBuilt},
	"GET /prompts":                                                    {mcp: notBuilt},
	"GET /proposals/{id}/panels/{panel_id}/data":                      {mcp: notBuilt, cli: notBuilt},
	"GET /proposals/{id}/variables/{name}/values":                     {mcp: notBuilt, cli: notBuilt},
	"GET /provision":                                                  {mcp: adminHumanOnly, cli: notBuilt},
	"GET /provision/applied":                                          {mcp: notBuilt},
	"GET /public/{token}":                                             {mcp: publicRoutes, cli: publicRoutes},
	"GET /public/{token}/panels/{panel_id}/data":                      {mcp: publicRoutes, cli: publicRoutes},
	"GET /public/{token}/rca":                                         {mcp: publicRoutes, cli: publicRoutes},
	"GET /public/{token}/rca/snapshots/{snapshot_id}":                 {mcp: publicRoutes, cli: publicRoutes},
	"GET /public/{token}/variables/{name}/values":                     {mcp: publicRoutes, cli: publicRoutes},
	"GET /repairs":                                                    {mcp: notBuilt, cli: notBuilt},
	"GET /custom-agent-tools":                                         {mcp: notBuilt, cli: notBuilt},
	"GET /custom-agents/{id}/threads":                                 {mcp: notBuilt, cli: notBuilt},
	"GET /custom-agents/{id}/versions/{version}":                      {mcp: notBuilt, cli: notBuilt},
	"GET /service-accounts":                                           {mcp: adminHumanOnly},
	"GET /service-accounts/{id}":                                      {mcp: adminHumanOnly},
	"GET /service-accounts/{id}/keys":                                 {mcp: adminHumanOnly, cli: keysCannotManageKeys},
	"GET /signals/changed":                                            {mcp: notBuilt, cli: notBuilt},
	"GET /signals/recent":                                             {mcp: notBuilt, cli: notBuilt},
	"GET /signals/services":                                           {mcp: notBuilt, cli: notBuilt},
	"GET /signals/suggestions":                                        {mcp: notBuilt, cli: notBuilt},
	"GET /snapshots/{id}":                                             {mcp: notBuilt, cli: notBuilt},
	"GET /teams":                                                      {mcp: adminHumanOnly},
	"GET /teams/{id}":                                                 {mcp: adminHumanOnly},
	"GET /users":                                                      {mcp: adminHumanOnly},
	"GET /model-providers":                                            {mcp: providersAdminOnly},
	"GET /webhooks":                                                   {mcp: webhooksAdminOnly},
	"GET /webhooks/{id}/deliveries":                                   {mcp: webhooksAdminOnly},
	"PATCH /datasources/{uid}":                                        {mcp: adminHumanOnly},
	"PATCH /grafana/{id}":                                             {mcp: usersDecisions, cli: usersDecisions},
	"PATCH /mcp-sources/{uid}":                                        {mcp: mcpSources},
	"PATCH /me/grants/{id}":                                           {mcp: usersDecisions, cli: browserOnlyRoutes},
	"PATCH /prompts/{id}":                                             {mcp: notBuilt, cli: notBuilt},
	"PATCH /custom-agents/drafts/{id}":                                {mcp: notBuilt, cli: notBuilt},
	"PATCH /me/preferences":                                           {mcp: preferencesOwn, cli: preferencesOwn},
	"PATCH /service-accounts/{id}":                                    {mcp: adminHumanOnly, cli: keysCannotManageKeys},
	"PATCH /service-accounts/{id}/keys/{key_id}":                      {mcp: adminHumanOnly, cli: keysCannotManageKeys},
	"PATCH /teams/{id}":                                               {mcp: adminHumanOnly},
	"PATCH /users/{id}":                                               {mcp: adminHumanOnly, cli: browserOnlyRoutes},
	"PATCH /model-providers/{id}":                                     {mcp: providersAdminOnly},
	"PATCH /webhooks/{id}":                                            {mcp: webhooksAdminOnly},
	"POST /auth/cli/requests/{id}/approve":                            {mcp: cliSignInUsers, cli: cliSignInUsers},
	"POST /auth/cli/requests/{id}/deny":                               {mcp: cliSignInUsers, cli: cliSignInUsers},
	"POST /auth/cli/token":                                            {mcp: cliSignInUsers},
	"POST /auth/link":                                                 {mcp: authOutside, cli: authOutside},
	"POST /auth/logout":                                               {mcp: authOutside, cli: authOutside},
	"POST /auth/sso/callback":                                         {mcp: authOutside, cli: authOutside},
	"POST /chats/{id}/pins":                                           {mcp: notBuilt, cli: notBuilt},
	"POST /dashboards":                                                {cli: notBuilt},
	"POST /dashboards/{id}/actions":                                   {mcp: notBuilt, cli: browserOnlyRoutes},
	"POST /dashboards/{id}/suggestions":                               {mcp: notBuilt, cli: notBuilt},
	"POST /dashboards/{id}/versions":                                  {cli: notBuilt},
	"POST /dashboards/{id}/viewers":                                   {mcp: notBuilt, cli: notBuilt},
	"POST /dashboards/{id}/views":                                     {mcp: notBuilt, cli: viewsUsersOnly},
	"POST /datasource-access-requests/{id}/decline":                   {mcp: usersDecisions, cli: usersDecisions},
	"POST /datasource-access-requests/{id}/grant":                     {mcp: usersDecisions, cli: usersDecisions},
	"POST /datasources":                                               {mcp: adminHumanOnly},
	"POST /datasources/test":                                          {mcp: adminHumanOnly},
	"POST /datasources/{uid}/access-requests":                         {mcp: usersDecisions, cli: usersDecisions},
	"POST /datasources/{uid}/log-volume":                              {mcp: notBuilt},
	"POST /datasources/{uid}/preview":                                 {mcp: notBuilt, cli: notBuilt},
	"POST /runs/{id}/answer/dashboard":                                {mcp: notBuilt},
	"POST /grafana":                                                   {mcp: usersDecisions, cli: usersDecisions},
	"POST /grafana/link":                                              {mcp: usersDecisions, cli: usersDecisions},
	"POST /grafana/{id}/imports":                                      {mcp: usersDecisions},
	"POST /grafana/{id}/imports/{sync_id}/cancel":                     {mcp: usersDecisions, cli: notBuilt},
	"POST /grafana/{id}/test":                                         {mcp: usersDecisions, cli: usersDecisions},
	"POST /dashboard-health/repairs":                                  {mcp: notBuilt},
	"POST /imports/preview":                                           {mcp: notBuilt},
	"POST /inbox/read":                                                {mcp: notBuilt, cli: notBuilt},
	"POST /invites":                                                   {mcp: adminHumanOnly},
	"POST /mcp-sources":                                               {mcp: mcpSources},
	"POST /mcp-sources/{uid}/discover":                                {mcp: mcpSources},
	"POST /mcp-sources/{uid}/tools/approve-read-only":                 {mcp: mcpSources},
	"POST /mcp-sources/{uid}/tools/{name}/approve":                    {mcp: mcpSources},
	"POST /mcp-sources/{uid}/tools/{name}/revoke":                     {mcp: mcpSources},
	"POST /oauth/requests/{id}/approve":                               {mcp: browserBound, cli: browserBound},
	"POST /oauth/requests/{id}/deny":                                  {mcp: browserBound, cli: browserBound},
	"POST /observations/{id}/blocks/preview":                          {mcp: notBuilt, cli: notBuilt},
	"POST /runs/{id}/build/save":                                      {mcp: draftsRequesterOnly, cli: notBuilt},
	"POST /runs/{id}/proposal":                                        {mcp: notBuilt, cli: notBuilt},
	"POST /runs/{id}/resume":                                          {mcp: notBuilt},
	"POST /outbound-domains":                                          {mcp: adminHumanOnly, cli: browserOnlyRoutes},
	"POST /prompts":                                                   {mcp: notBuilt, cli: notBuilt},
	"POST /signals/recent":                                            {mcp: notBuilt, cli: notBuilt},
	"POST /provision/apply":                                           {mcp: notBuilt},
	"POST /provision/run":                                             {mcp: adminHumanOnly, cli: notBuilt},
	"POST /repairs":                                                   {mcp: notBuilt, cli: notBuilt},
	"POST /custom-agents/a2a-card":                                    {mcp: a2aAdminOnly, cli: notBuilt},
	"POST /custom-agents/pause-all":                                   {mcp: adminPausesAll},
	"POST /custom-agents/{id}/apply-draft":                            {cli: notBuilt},
	"POST /custom-agents/{id}/draft-change":                           {mcp: notBuilt, cli: notBuilt},
	"POST /custom-agents/{id}/versions/{version}/revert":              {mcp: notBuilt, cli: notBuilt},
	"POST /custom-agents/resume-all":                                  {mcp: adminPausesAll},
	"POST /service-accounts":                                          {mcp: adminHumanOnly, cli: keysCannotManageKeys},
	"POST /service-accounts/{id}/keys":                                {mcp: adminHumanOnly, cli: keysCannotManageKeys},
	"POST /teams":                                                     {mcp: adminHumanOnly},
	"POST /threads/{id}/read":                                         {mcp: notBuilt, cli: notBuilt},
	"POST /users/{id}/deactivate":                                     {mcp: adminHumanOnly},
	"POST /users/{id}/reactivate":                                     {mcp: adminHumanOnly},
	"POST /model-providers":                                           {mcp: providersAdminOnly},
	"POST /model-providers/refresh":                                   {mcp: providersAdminOnly},
	"PUT /model-providers/{id}/hidden-models":                         {mcp: providersAdminOnly},
	"PUT /model-providers/default-model":                              {mcp: providersAdminOnly},
	"POST /webhooks":                                                  {mcp: webhooksAdminOnly},
	"POST /webhooks/{id}/secret":                                      {mcp: webhooksAdminOnly},
	"POST /webhooks/{id}/skip":                                        {mcp: webhooksAdminOnly},
	"POST /webhooks/{id}/test":                                        {mcp: webhooksAdminOnly},
	"POST /workspace/secret-key/rotate":                               {mcp: rotationAdminOnly},
	"POST /license":                                                   {mcp: licenseSuperuserOnly, cli: licenseSuperuserOnly},
	"POST /workspaces":                                                {mcp: installSuperusersOnly},
	"GET /workspace/settings":                                         {mcp: settingsAdminOnly},
	"GET /workspaces":                                                 {mcp: installSuperusersOnly},
	"GET /workspaces/{id}/members":                                    {mcp: installSuperusersOnly},
	"PATCH /workspace/settings":                                       {mcp: settingsAdminOnly},
	"PATCH /workspace":                                                {mcp: settingsAdminOnly},
	"PATCH /workspaces/{id}":                                          {mcp: installSuperusersOnly},
	"PUT /chats/{id}/queued-turn":                                     {mcp: notBuilt, cli: notBuilt},
	"PUT /chats/{id}/responder":                                       {mcp: notBuilt, cli: notBuilt},
	"PUT /dashboards/{id}/star":                                       {cli: notBuilt},
	"PUT /folders/{id}/permissions":                                   {mcp: adminHumanOnly},
	"PUT /inbox/items/{seq}":                                          {cli: notBuilt},
	"PUT /install-superusers/{id}":                                    {mcp: installSuperusersOnly},
	"PUT /me/home-dashboard":                                          {cli: notBuilt},
	"PUT /teams/{id}/members/{user_id}":                               {mcp: adminHumanOnly},
	"PUT /datasources/{uid}/user-groups":                              {mcp: adminHumanOnly, cli: adminHumanOnly},
	"PUT /workspaces/{id}/members/{user_id}":                          {mcp: installSuperusersOnly},
}

var toolsWithoutAnOperation = map[string]string{
	"propose_action":   "It asks a user to approve one call of an outside MCP server's tool; a person calls that server directly.",
	"call_mcp_tool":    "It calls a tool of an outside MCP server for an agent; a person calls that server directly.",
	"find_mcp_tools":   "It finds a tool of an outside MCP server for an agent to call.",
	"list_mcp_sources": "It lists the outside MCP servers an agent may call; an Admin sees them with `observebase mcp-sources list`.",
	"check_change":     "It tells an agent that writes code what its change touches; a person reads the service map and each service's page.",
	"claim_run":        workAsAnAgent,
	"get_run_brief":    workAsAnAgent,
	"report_run":       workAsAnAgent,
	"finish_run":       workAsAnAgent,
	"release_run":      workAsAnAgent,
	"find_existing":    "It tells an agent that a dashboard already answers a request before it builds one; a person searches.",
	"get_spec_guide":   "It is the guide an agent reads before it writes a dashboard; a person reads the docs.",
	"show_panel":       "It draws a panel inside an MCP client's own window; a person opens the panel.",
	"whats_changed":    planned,
}

var commandsWithoutAnOperation = map[string]string{
	"observebase completion bash":   writesShellCompletion,
	"observebase completion fish":   writesShellCompletion,
	"observebase completion zsh":    writesShellCompletion,
	"observebase dashboards sample": "It prints an example dashboard that the CLI holds.",
	"observebase dashboards schema": "It prints the dashboard schema that the CLI holds.",
	"observebase skill install":     "It writes the agent guide to the computer it runs on.",
	"observebase version":           "It prints the version of the CLI itself.",
}

const (
	planned               = "Planned."
	workAsAnAgent         = "Only an agent claims a run and works on it, over MCP."
	writesShellCompletion = "It prints a script for the shell it runs in."
)
