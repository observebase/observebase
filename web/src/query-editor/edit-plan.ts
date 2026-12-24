export type TextEdit = { from: number; to: number; insert: string }

export type EditPlan = (doc: string, from: number, to: number) => TextEdit

export function insertPlan(text: string): EditPlan {
  return (_doc, from, to) => ({ from, to, insert: text })
}
