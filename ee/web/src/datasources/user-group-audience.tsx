import { useQuery } from "@tanstack/react-query"

import { userGroupsQuery } from "./queries"

export function UserGroupAudience({ uid }: { uid: string }) {
  const groups = useQuery(userGroupsQuery(uid))
  return groups.data?.length ? "User groups" : "Admins only"
}
