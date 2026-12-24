import { auditDatasourceUid } from "@/audit/audit-source"
import { useDatasources } from "@/datasources/queries"

export const noDatasourcePlaceholder =
  "Add a datasource to ask. The agent will not answer from memory."

export function listsNoDatasource(list: readonly unknown[] | undefined) {
  return list !== undefined && list.length === 0
}

export function useNoDatasource(): boolean {
  return listsNoDatasource(useDatasources().data)
}

export function listsNoAddedDatasource(
  list: readonly { uid: string }[] | undefined
) {
  return listsNoDatasource(
    list?.filter(({ uid }) => uid !== auditDatasourceUid)
  )
}

export function useNoAddedDatasource(): boolean {
  return listsNoAddedDatasource(useDatasources().data)
}
