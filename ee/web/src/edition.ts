import type { Edition } from "@/edition/slots"
import { readsAudit, roleAtLeast } from "@/lib/roles"
import { base } from "@/lib/workspace-base"

import { ApprovalRulesSection } from "./approvals/approval-rules-section"
import { AuditRecordSection } from "./audit/audit-record-section"
import { saveUserGroups } from "./datasources/queries"
import { UserGroupAudience } from "./datasources/user-group-audience"
import { UserGroupPicker } from "./datasources/user-group-picker"
import { LicenseNotice } from "./license/license-notice"
import { LicenseSection } from "./license/license-section"
import {
  RailWorkspaceSwitcher,
  WorkspaceSwitcher,
} from "./workspaces/workspace-switcher"

export const edition: Edition = {
  namesWorkspace: true,
  SidebarWorkspace: WorkspaceSwitcher,
  RailWorkspace: RailWorkspaceSwitcher,
  Notice: LicenseNotice,
  datasourceUserGroups: {
    Audience: UserGroupAudience,
    Picker: UserGroupPicker,
    save: saveUserGroups,
  },
  settingsSections: [
    {
      id: "action-approvals",
      label: "Action approvals",
      shownTo: (principal) => roleAtLeast(principal.role, "admin"),
      Component: ApprovalRulesSection,
    },
    {
      id: "audit-record",
      label: "Audit record",
      shownTo: (principal) =>
        principal.install_superuser === true ||
        (base === "" && readsAudit(principal.role)),
      Component: AuditRecordSection,
    },
    {
      id: "license",
      label: "License",
      shownTo: (principal) => principal.manages_install === true,
      Component: LicenseSection,
    },
  ],
}
