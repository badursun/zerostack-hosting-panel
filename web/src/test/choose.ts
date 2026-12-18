import { fireEvent, screen } from '@testing-library/react'

// Radix Select uses pointer capture and scrolling, which jsdom does not implement.
if (!Element.prototype.hasPointerCapture) Element.prototype.hasPointerCapture = () => false
if (!Element.prototype.setPointerCapture) Element.prototype.setPointerCapture = () => undefined
if (!Element.prototype.releasePointerCapture) Element.prototype.releasePointerCapture = () => undefined
Element.prototype.scrollIntoView ??= () => undefined

/** Opens a Radix Select trigger and clicks the option with the given readable name. */
export async function chooseOption(trigger: HTMLElement, name: string | RegExp) {
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false })
  fireEvent.keyDown(trigger, { key: 'Enter' })
  fireEvent.click(await screen.findByRole('option', { name }))
}
