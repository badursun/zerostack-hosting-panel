import { useEffect, useState } from 'react'
import { performanceApi } from '@/api/hooks'
import type { ImageStep } from '@/api/types'

/** How often new lines are fetched while a conversion runs. */
const EVERY = 600

/** The lines of the running conversion as they come. They stay when it has ended, until the next one. */
export function useImageProgress(siteId: string, running: boolean) {
  const [steps, setSteps] = useState<ImageStep[]>([])
  useEffect(() => {
    if (!running) return
    let next = 0
    let ended = false
    let timer: ReturnType<typeof setTimeout> | undefined
    async function fetchMore() {
      try {
        const answer = await performanceApi.imagesProgress(siteId, next)
        if (ended) return
        const fresh = next === 0 || answer.next < next
        next = answer.next
        if (fresh) setSteps(answer.steps)
        else if (answer.steps.length > 0) setSteps((before) => [...before, ...answer.steps])
      } catch {
        // The next one may get through.
      }
      if (!ended) timer = setTimeout(() => void fetchMore(), EVERY)
    }
    void fetchMore()
    return () => {
      ended = true
      clearTimeout(timer)
      // The last lines come after the job has ended.
      void performanceApi.imagesProgress(siteId, next).then(
        (answer) => answer.steps.length > 0 && answer.next >= next && setSteps((before) => [...before, ...answer.steps]),
        () => undefined,
      )
    }
  }, [siteId, running])
  return steps
}
