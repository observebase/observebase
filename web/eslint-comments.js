const allowed =
  /^\s*(eslint-|@ts-|@vitest-environment\b|@vite-ignore\b|[@#]__PURE__|[@#] source(Mapping)?URL=|prettier-ignore)|\bcopyright\b|\bSPDX-|\blicensed under\b|\bSBOM\b/i

const licenseName =
  /\b(Apache-2\.0|MIT|ISC|BSD-[0-9]-Clause|MPL-2\.0|CC0-1\.0|(A|L)?GPL-[0-9]\.[0-9])\b/

export const commentPolicy = {
  plugins: {
    comments: {
      rules: {
        none: {
          meta: { type: "suggestion", schema: [] },
          create: (context) => ({
            Program() {
              for (const comment of context.sourceCode.getAllComments()) {
                if (
                  comment.type === "Shebang" ||
                  allowed.test(comment.value) ||
                  licenseName.test(comment.value)
                )
                  continue
                context.report({
                  loc: comment.loc,
                  message:
                    "Write no comments: let a name, a helper or a type say it, or the commit message. Only license notices and directives that tools read stay.",
                })
              }
            },
          }),
        },
      },
    },
  },
  rules: { "comments/none": "error" },
}
