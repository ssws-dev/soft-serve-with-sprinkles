export default function CodeView({ content }: { content: string }) {
  const lines = content.replace(/\n$/, '').split('\n')
  return (
    <div className="overflow-x-auto rounded-xl border border-black/5 bg-white">
      <table className="border-collapse font-mono text-[13px] leading-relaxed">
        <tbody>
          {lines.map((line, i) => (
            <tr key={i} className="hover:bg-neutral-50">
              <td className="sticky left-0 select-none border-r border-black/5 bg-white px-3 text-right align-top text-neutral-300">
                {i + 1}
              </td>
              <td className="whitespace-pre px-4 text-neutral-800">{line || ' '}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
