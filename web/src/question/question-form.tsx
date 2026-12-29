import {
  useId,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react"
import { CheckIcon } from "lucide-react"
import { flushSync } from "react-dom"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { focusRing } from "@/components/ui/field-style"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useCoarsePointer } from "@/lib/coarse-pointer"
import { sendsOnEnter } from "@/lib/shortcuts"
import { cn } from "@/lib/utils"

import {
  holdQuestionDraft,
  noDrafts,
  useQuestionDrafts,
} from "./question-drafts"
import {
  answerOf,
  decideWords,
  emptyDraft,
  maxAnswerLength,
  withPick,
  withText,
  withTyped,
  type Draft,
  type QuestionAnswer,
  type QuestionItem,
} from "./question-model"

const typeAnother = "Type another answer"
const missingText = "Answer this question too, or let the agent decide."
const typedValue = "typed"

const rowClass =
  "flex min-h-10 w-full items-center gap-2.5 rounded-control border px-3 py-[7px] text-left text-13 narrow:min-h-11"

function rowState(selected: boolean): string {
  return selected
    ? "border-selection-strong bg-primary-container"
    : "hover:bg-muted"
}

function OptionWords({ option }: { option: QuestionItem["options"][number] }) {
  return (
    <>
      <span className="min-w-0 flex-1 wrap-anywhere">
        <span className="font-medium">{option.label}</span>
        {option.description === "" ? null : (
          <span className="text-muted-foreground"> {option.description}</span>
        )}
      </span>
      {option.recommended ? <Badge variant="accent">Recommended</Badge> : null}
    </>
  )
}

type FieldProps = {
  item: QuestionItem
  draft: Draft
  onDraft: (draft: Draft) => void
  onEnter: () => void
}

function TextRow({
  item,
  draft,
  onDraft,
  onEnter,
  control,
}: FieldProps & { control?: ReactNode }) {
  const coarse = useCoarsePointer()
  const enter = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (!sendsOnEnter(event, coarse)) return
    event.preventDefault()
    if (draft.text.trim() !== "") onEnter()
  }
  return (
    <div className={cn(rowClass, rowState(draft.typed && !draft.decided))}>
      {control}
      <textarea
        aria-label={typeAnother}
        placeholder={typeAnother}
        rows={1}
        maxLength={maxAnswerLength}
        value={draft.text}
        enterKeyHint={coarse ? "enter" : "send"}
        onChange={(event) => onDraft(withText(item, draft, event.target.value))}
        onKeyDown={enter}
        className={cn(
          "field-sizing-content max-h-40 min-w-0 flex-1 resize-none rounded-sm bg-transparent placeholder:text-muted-foreground narrow:text-base",
          focusRing
        )}
      />
    </div>
  )
}

function OneClickOptions({
  item,
  draft,
  labelledBy,
  onPick,
}: {
  item: QuestionItem
  draft: Draft
  labelledBy: string
  onPick: (label: string) => void
}) {
  const picked = new Set(draft.picked)
  return (
    <div
      role="group"
      aria-labelledby={labelledBy}
      className="flex flex-col gap-1.5"
    >
      {item.options.map((option) => (
        <button
          key={option.label}
          type="button"
          onClick={() => onPick(option.label)}
          className={cn(
            rowClass,
            focusRing,
            rowState(picked.has(option.label))
          )}
        >
          <OptionWords option={option} />
        </button>
      ))}
    </div>
  )
}

function RadioOptions({
  labelledBy,
  ...field
}: FieldProps & { labelledBy: string }) {
  const { item, draft, onDraft } = field
  const picked = item.options.findIndex(
    (option) => option.label === draft.picked[0]
  )
  const value = draft.decided
    ? null
    : draft.typed
      ? typedValue
      : picked < 0
        ? null
        : String(picked)
  return (
    <RadioGroup
      aria-labelledby={labelledBy}
      value={value}
      onValueChange={(next) => {
        if (next === typedValue) {
          onDraft(withTyped(item, draft, true))
          return
        }
        const option = item.options[Number(next)]
        if (option !== undefined) onDraft(withPick(item, draft, option.label))
      }}
      className="gap-1.5"
    >
      {item.options.map((option, index) => (
        <label
          key={option.label}
          className={cn(rowClass, rowState(value === String(index)))}
        >
          <RadioGroupItem value={String(index)} />
          <OptionWords option={option} />
        </label>
      ))}
      <TextRow
        {...field}
        control={
          <RadioGroupItem value={typedValue} aria-label="Another answer" />
        }
      />
    </RadioGroup>
  )
}

function CheckboxOptions({
  labelledBy,
  ...field
}: FieldProps & { labelledBy: string }) {
  const { item, draft, onDraft } = field
  const picked = new Set(draft.picked)
  return (
    <div
      role="group"
      aria-labelledby={labelledBy}
      className="flex flex-col gap-1.5"
    >
      {item.options.map((option) => {
        const selected = !draft.decided && picked.has(option.label)
        return (
          <label
            key={option.label}
            className={cn(rowClass, rowState(selected))}
          >
            <Checkbox
              checked={selected}
              onCheckedChange={() =>
                onDraft(withPick(item, draft, option.label))
              }
            />
            <OptionWords option={option} />
          </label>
        )
      })}
      <TextRow
        {...field}
        control={
          <Checkbox
            aria-label="Another answer"
            checked={draft.typed && !draft.decided}
            onCheckedChange={(typed) => onDraft(withTyped(item, draft, typed))}
          />
        }
      />
    </div>
  )
}

function FormButtons({
  at,
  count,
  decided,
  sends,
  onDecide,
  onGoTo,
  onSend,
}: {
  at: number
  count: number
  decided: boolean
  sends: boolean
  onDecide: () => void
  onGoTo: (index: number) => void
  onSend: () => void
}) {
  const several = count > 1
  const last = at === count - 1
  return (
    <div className="flex items-center gap-1.5">
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="-ml-2.5 text-muted-foreground narrow:h-11"
        aria-pressed={several ? decided : undefined}
        onClick={onDecide}
      >
        {decideWords}
      </Button>
      <span className="ml-auto" />
      {several && at > 0 ? (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="narrow:h-11"
          onClick={() => onGoTo(at - 1)}
        >
          Back
        </Button>
      ) : null}
      {several && !last ? (
        <Button
          type="button"
          size="sm"
          className="narrow:h-11"
          onClick={() => onGoTo(at + 1)}
        >
          Next
        </Button>
      ) : null}
      {sends ? (
        <Button
          type="button"
          size="sm"
          className="narrow:h-11"
          onClick={onSend}
        >
          {several ? "Send answers" : "Send answer"}
        </Button>
      ) : null}
    </div>
  )
}

export function QuestionForm({
  draftKey,
  questions,
  sending,
  problem,
  onSend,
}: {
  draftKey: string
  questions: readonly QuestionItem[]
  sending: boolean
  problem: string | null
  onSend: (answers: QuestionAnswer[]) => void
}) {
  const id = useId()
  const drafts = useQuestionDrafts((state) => state[draftKey]) ?? noDrafts
  const [at, setAt] = useState(0)
  const [missing, setMissing] = useState(false)
  const headings = useRef(new Map<number, HTMLElement>())
  const several = questions.length > 1
  const last = at === questions.length - 1
  const draft = drafts[at] ?? emptyDraft
  const answers = questions.map((item, index) =>
    answerOf(item, drafts[index] ?? emptyDraft)
  )
  const oneClick = !several && questions[0]?.multiple === false

  function change(index: number, next: Draft) {
    setMissing(false)
    holdQuestionDraft(draftKey, index, next)
  }

  function goTo(index: number) {
    flushSync(() => setAt(index))
    headings.current.get(index)?.focus()
  }

  function send() {
    const unanswered = answers.indexOf(null)
    if (unanswered >= 0) {
      setMissing(true)
      goTo(unanswered)
      return
    }
    onSend(answers.filter((answer) => answer !== null))
  }

  function decide() {
    if (several) {
      change(at, { ...draft, decided: !draft.decided })
    } else {
      onSend([{ decide_for_me: true }])
    }
  }

  function fields(item: QuestionItem, index: number) {
    const own = drafts[index] ?? emptyDraft
    const headingId = `${id}-${index}`
    const field: FieldProps = {
      item,
      draft: own,
      onDraft: (next) => change(index, next),
      onEnter: () => {
        if (last) send()
        else goTo(index + 1)
      },
    }
    return (
      <div className="flex flex-col gap-2">
        <div>
          <p
            id={headingId}
            ref={(node) => {
              if (node === null) headings.current.delete(index)
              else headings.current.set(index, node)
            }}
            tabIndex={-1}
            className="text-sm font-semibold wrap-anywhere outline-none"
          >
            {item.question}
          </p>
          {item.multiple ? (
            <p className="text-xs text-muted-foreground">Choose one or more.</p>
          ) : null}
        </div>
        {oneClick ? (
          <div className="flex flex-col gap-1.5">
            <OneClickOptions
              item={item}
              draft={own}
              labelledBy={headingId}
              onPick={(label) => {
                change(index, withPick(item, own, label))
                onSend([{ choices: [label] }])
              }}
            />
            <TextRow {...field} />
          </div>
        ) : item.multiple ? (
          <CheckboxOptions {...field} labelledBy={headingId} />
        ) : (
          <RadioOptions {...field} labelledBy={headingId} />
        )}
      </div>
    )
  }

  const note = missing ? missingText : problem
  const sends = several ? last : !oneClick || draft.text.trim() !== ""
  return (
    <div aria-busy={sending} className="flex flex-col gap-2.5">
      {several ? (
        <Tabs
          value={at}
          onValueChange={(next: number) => {
            setMissing(false)
            setAt(next)
          }}
        >
          <TabsList className="-ml-1.5 h-auto max-w-full flex-wrap gap-0.5 bg-transparent p-0 narrow:h-auto">
            {questions.map((item, index) => {
              const answered = answers[index] !== null
              return (
                <TabsTrigger
                  key={index}
                  value={index}
                  aria-label={answered ? `${item.label}, answered` : item.label}
                  className="h-7 max-w-full data-active:bg-muted narrow:h-11"
                >
                  {answered ? (
                    <CheckIcon aria-hidden="true" className="text-status-ok" />
                  ) : null}
                  <span className="truncate">{item.label}</span>
                </TabsTrigger>
              )
            })}
          </TabsList>
          {questions.map((item, index) => (
            <TabsContent key={index} value={index}>
              {fields(item, index)}
            </TabsContent>
          ))}
        </Tabs>
      ) : (
        questions
          .slice(0, 1)
          .map((item) => <div key={item.label}>{fields(item, 0)}</div>)
      )}
      {note === null ? null : (
        <p role="alert" className="text-13 text-destructive">
          {note}
        </p>
      )}
      <FormButtons
        at={at}
        count={questions.length}
        decided={draft.decided}
        sends={sends}
        onDecide={decide}
        onGoTo={goTo}
        onSend={send}
      />
    </div>
  )
}
