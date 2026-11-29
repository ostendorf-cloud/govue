// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { fireEvent, render, screen, waitFor } from '@testing-library/vue'
import { describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, reactive, ref } from 'vue'

import { createClient } from '../api/client'
import { useForm } from '../composables/useForm'
import { createGovueI18n } from '../i18n/plugin'
import GovueButton from './GovueButton.vue'
import GovueField from './GovueField.vue'
import GovueFileInput from './GovueFileInput.vue'

type FileInputProps = InstanceType<typeof GovueFileInput>['$props']
type FieldProps = InstanceType<typeof GovueField>['$props']

const MB = 1024 * 1024

function pngFile(size = 10, name = 'lamp.png'): File {
  const file = new File(['x'], name, { type: 'image/png' })
  // The content stays tiny, the size is what the check reads.
  Object.defineProperty(file, 'size', { value: size })
  return file
}

/** standalone renders the control on its own, named by an attribute. */
function standalone(props: Partial<FileInputProps> = {}) {
  return render(GovueFileInput, { props, attrs: { 'aria-label': 'Picture' } })
}

/** choose is what the browser does when the picker closes with these files. */
function choose(input: HTMLElement, files: File[]) {
  // jsdom has no picker, and a file list cannot be assigned: define it.
  Object.defineProperty(input, 'files', { value: files, configurable: true })
  return fireEvent(input, new Event('change', { bubbles: true }))
}

function picker(): HTMLInputElement {
  return screen.getByLabelText('Picture')
}

/** fieldWithInput is the normal pairing: the field labels the input. */
function fieldWithInput(fieldProps: FieldProps, inputProps: Partial<FileInputProps> = {}) {
  return defineComponent({
    setup() {
      return () => h(GovueField, fieldProps, { default: () => h(GovueFileInput, inputProps) })
    },
  })
}

describe('GovueFileInput', () => {
  it('is a native file input with the accept list', () => {
    standalone({ accept: 'image/png,.jpg' })

    expect(picker()).toHaveAttribute('type', 'file')
    expect(picker()).toHaveAttribute('accept', 'image/png,.jpg')
  })

  it('says what it accepts and how large a file may be', () => {
    standalone({ accept: 'image/png,image/jpeg', maxSize: 5 * MB })

    expect(picker()).toHaveAccessibleDescription('Accepted: PNG, JPEG. Maximum size: 5 MB.')
  })

  it('has no description without a limit to name', () => {
    standalone()

    expect(picker()).not.toHaveAttribute('aria-describedby')
  })

  it('names the size in German under the language layer', () => {
    render(GovueFileInput, {
      props: { maxSize: 1536 },
      attrs: { 'aria-label': 'Bild' },
      global: { plugins: [createGovueI18n({ locale: 'de' })] },
    })

    expect(screen.getByLabelText('Bild')).toHaveAccessibleDescription('Maximale Größe: 1,5 KB.')
  })

  it('hands a valid file to the model', async () => {
    const view = standalone({ accept: 'image/png', maxSize: MB })
    const file = pngFile()

    await choose(picker(), [file])

    expect(view.emitted('update:modelValue').at(-1)).toEqual([file])
    expect(view.emitted()).not.toHaveProperty('reject')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(picker()).not.toHaveAttribute('aria-invalid')
  })

  it('takes a file of exactly the largest size', async () => {
    const view = standalone({ maxSize: MB })
    const file = pngFile(MB)

    await choose(picker(), [file])

    expect(view.emitted('update:modelValue').at(-1)).toEqual([file])
  })

  it('turns down a file of the wrong type', async () => {
    // A file was chosen before: the refusal takes the choice away.
    const view = standalone({ accept: 'image/png', modelValue: pngFile() })
    const file = new File(['x'], 'notes.pdf', { type: 'application/pdf' })

    await choose(picker(), [file])

    expect(view.emitted('reject')).toEqual([[file, 'type']])
    expect(view.emitted('update:modelValue').at(-1)).toEqual([null])
    expect(screen.getByRole('alert')).toHaveTextContent('This file type is not accepted.')
    expect(picker()).toHaveAttribute('aria-invalid', 'true')
    expect(picker()).toHaveAccessibleDescription('Accepted: PNG. This file type is not accepted.')
  })

  it('turns down a file that is too large and names the limit', async () => {
    const view = standalone({ accept: 'image/png', maxSize: MB, modelValue: pngFile() })
    const file = pngFile(MB + 1)

    await choose(picker(), [file])

    expect(view.emitted('reject')).toEqual([[file, 'size']])
    expect(view.emitted('update:modelValue').at(-1)).toEqual([null])
    expect(screen.getByRole('alert')).toHaveTextContent(
      'This file is too large. The maximum size is 1 MB.',
    )
    expect(picker()).toHaveAttribute('aria-invalid', 'true')
  })

  it('names the wrong type before the size when a file is both', async () => {
    const view = standalone({ accept: 'image/png', maxSize: 1 })
    const file = new File(['xx'], 'notes.pdf', { type: 'application/pdf' })

    await choose(picker(), [file])

    expect(view.emitted('reject')).toEqual([[file, 'type']])
  })

  it('empties the native input of a file it turned down', async () => {
    standalone({ accept: 'image/png' })
    const input = picker()
    const valueSetter = vi.fn()
    Object.defineProperty(input, 'value', { set: valueSetter, get: () => 'C:\\fakepath\\x' })

    await choose(input, [new File(['x'], 'notes.pdf', { type: 'application/pdf' })])

    expect(valueSetter).toHaveBeenCalledWith('')
  })

  it('lets go of the message once a good file is chosen', async () => {
    const view = standalone({ accept: 'image/png' })
    await choose(picker(), [new File(['x'], 'notes.pdf', { type: 'application/pdf' })])
    expect(screen.getByRole('alert')).toBeInTheDocument()
    const file = pngFile()

    await choose(picker(), [file])

    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(view.emitted('update:modelValue').at(-1)).toEqual([file])
  })

  it('clears the choice and the message when the picker closes with no file', async () => {
    const view = standalone({ accept: 'image/png', modelValue: pngFile() })
    await choose(picker(), [new File(['x'], 'notes.pdf', { type: 'application/pdf' })])
    expect(screen.getByRole('alert')).toBeInTheDocument()

    await choose(picker(), [])

    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(view.emitted('update:modelValue').at(-1)).toEqual([null])
  })

  it('keeps the choice when the dialog is cancelled', async () => {
    const view = standalone()
    await choose(picker(), [pngFile()])
    const emitted = view.emitted('update:modelValue').length

    await fireEvent(picker(), new Event('cancel'))

    expect(view.emitted('update:modelValue')).toHaveLength(emitted)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('empties the native input when the model is cleared from outside', async () => {
    const view = standalone({ modelValue: pngFile() })
    const input = picker()
    const valueSetter = vi.fn()
    Object.defineProperty(input, 'value', { set: valueSetter, get: () => '' })

    await view.rerender({ modelValue: null })

    expect(valueSetter).toHaveBeenCalledWith('')
  })

  it('keeps the refusal when the same file is chosen again', async () => {
    standalone({ accept: 'image/png' })
    const file = new File(['x'], 'notes.pdf', { type: 'application/pdf' })

    await choose(picker(), [file])
    await choose(picker(), [file])

    expect(screen.getByRole('alert')).toHaveTextContent('This file type is not accepted.')
  })

  it('lets go of the refusal when the owner sets a file into the model', async () => {
    const picked = ref<File | null>(null)
    render(
      defineComponent({
        setup: () => () =>
          h(GovueFileInput, {
            accept: 'image/png',
            modelValue: picked.value,
            'onUpdate:modelValue': (file: File | null) => (picked.value = file),
            'aria-label': 'Picture',
          }),
      }),
    )
    await choose(picker(), [new File(['x'], 'notes.pdf', { type: 'application/pdf' })])
    expect(screen.getByRole('alert')).toBeInTheDocument()

    picked.value = pngFile()

    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument())
  })

  it('lets go of the refusal when a reset takes the error from the field', async () => {
    const error = ref<string | undefined>('Please add a picture.')
    render(
      defineComponent({
        setup: () => () =>
          h(
            GovueField,
            { label: 'Picture', error: error.value },
            { default: () => h(GovueFileInput, { accept: 'image/png' }) },
          ),
      }),
    )
    await choose(picker(), [new File(['x'], 'notes.pdf', { type: 'application/pdf' })])
    expect(screen.getByText('This file type is not accepted.')).toBeInTheDocument()

    error.value = undefined

    await waitFor(() =>
      expect(screen.queryByText('This file type is not accepted.')).not.toBeInTheDocument(),
    )
  })

  it('keeps the refusal when the owner drops the error in answer to it', async () => {
    const error = ref<string | undefined>('Please add a picture.')
    render(
      defineComponent({
        setup: () => () =>
          h(
            GovueField,
            { label: 'Picture', error: error.value },
            {
              default: () =>
                h(GovueFileInput, {
                  accept: 'image/png',
                  onReject: () => (error.value = undefined),
                }),
            },
          ),
      }),
    )

    await choose(picker(), [new File(['x'], 'notes.pdf', { type: 'application/pdf' })])
    await nextTick()
    await nextTick()

    expect(screen.getByText('This file type is not accepted.')).toBeInTheDocument()
  })

  /** formWithInput renders the control inside a native form, as a plain page would. */
  function formWithInput(model: { file: File | null }) {
    return render(
      defineComponent({
        setup: () => () =>
          h('form', { 'data-testid': 'native-form' }, [
            h(GovueFileInput, {
              accept: 'image/png',
              modelValue: model.file,
              'onUpdate:modelValue': (file: File | null) => (model.file = file),
              'aria-label': 'Picture',
            }),
          ]),
      }),
    )
  }

  it('lets go of the refusal when the native form resets', async () => {
    formWithInput({ file: null })
    await choose(picker(), [new File(['x'], 'notes.pdf', { type: 'application/pdf' })])
    expect(screen.getByRole('alert')).toBeInTheDocument()

    expect(() => screen.getByTestId<HTMLFormElement>('native-form').reset()).not.toThrow()

    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument())
  })

  it('clears the model when the native form resets', async () => {
    const model = reactive<{ file: File | null }>({ file: null })
    formWithInput(model)
    await choose(picker(), [pngFile()])
    expect(model.file).not.toBeNull()

    screen.getByTestId<HTMLFormElement>('native-form').reset()

    await waitFor(() => expect(model.file).toBeNull())
  })

  it('stops listening to the native form once it is unmounted', () => {
    const added = vi.spyOn(HTMLFormElement.prototype, 'addEventListener')
    const removed = vi.spyOn(HTMLFormElement.prototype, 'removeEventListener')
    const view = formWithInput({ file: null })
    const handler = added.mock.calls.find(([type]) => type === 'reset')?.[1]
    expect(handler).toBeTypeOf('function')

    view.unmount()

    expect(removed).toHaveBeenCalledWith('reset', handler)
    added.mockRestore()
    removed.mockRestore()
  })

  it('adds the ids of the caller to its own in aria-describedby', () => {
    render(
      defineComponent({
        setup: () => () =>
          h('div', [
            h('p', { id: 'upload-note' }, 'Photos only.'),
            h(GovueFileInput, {
              accept: 'image/png',
              'aria-label': 'Picture',
              'aria-describedby': 'upload-note',
            }),
          ]),
      }),
    )

    expect(picker()).toHaveAccessibleDescription('Photos only. Accepted: PNG.')
  })

  it('puts the ids of the caller first, then the field and the hint', () => {
    render(
      fieldWithInput({ label: 'Picture', hint: 'Show the lamp.' }, {
        accept: 'image/png',
        'aria-describedby': 'upload-note',
      } as Partial<FileInputProps>),
    )

    const ids = picker().getAttribute('aria-describedby')?.split(' ') ?? []
    expect(ids[0]).toBe('upload-note')
    expect(ids).toHaveLength(3)
  })

  it('is disabled by the prop and by the field around it', () => {
    const view = standalone({ disabled: true })
    expect(picker()).toBeDisabled()
    view.unmount()

    render(fieldWithInput({ label: 'Picture', disabled: true }))
    expect(screen.getByLabelText('Picture')).toBeDisabled()
  })

  it('takes its label, its hint and its error from the field', () => {
    render(
      fieldWithInput(
        {
          label: 'Picture',
          hint: 'Show the lamp.',
          error: 'Please add a picture.',
          required: true,
        },
        { accept: 'image/png', maxSize: MB },
      ),
    )

    const input = screen.getByLabelText('Picture (required)')
    expect(input).toHaveAttribute('required')
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(input).toHaveAccessibleDescription(
      'Show the lamp. Please add a picture. Accepted: PNG. Maximum size: 1 MB.',
    )
  })

  it('passes a name through to the input, for a plain form post', () => {
    render(GovueFileInput, { attrs: { name: 'picture', 'aria-label': 'Picture' } })

    expect(picker()).toHaveAttribute('name', 'picture')
  })
})

describe('GovueFileInput with useForm and the client', () => {
  /** A form that uploads its file through the client, the pattern of the docs. */
  function uploadForm(fetchStub: typeof globalThis.fetch) {
    const client = createClient({ fetch: fetchStub, csrfToken: () => 'token-42' })
    return defineComponent({
      setup() {
        const form = useForm<{ picture: File | null }>({
          initial: { picture: null },
          validate: (values) => (values.picture ? {} : { picture: 'Please choose a picture.' }),
          submit: async (values) => {
            const body = new FormData()
            body.append('picture', values.picture as File)
            await client.upload('/wishes/7/picture', body)
          },
        })
        const picture = ref<File | null>(null)
        return () =>
          h('form', { onSubmit: (event: Event) => event.preventDefault() }, [
            h(
              GovueField,
              { label: 'Picture', error: form.errorOf('picture') },
              {
                default: () =>
                  h(GovueFileInput, {
                    accept: 'image/png',
                    maxSize: MB,
                    modelValue: picture.value,
                    'onUpdate:modelValue': (file: File | null) => {
                      picture.value = file
                      form.values.picture = file
                    },
                  }),
              },
            ),
            h(GovueButton, { onClick: form.handleSubmit }, () => 'Send'),
          ])
      },
    })
  }

  it('uploads the chosen file with the CSRF token', async () => {
    const fetchStub = vi.fn(() =>
      Promise.resolve(new Response(null, { status: 204 })),
    ) as unknown as typeof globalThis.fetch
    render(uploadForm(fetchStub))
    const file = pngFile()

    await choose(screen.getByLabelText('Picture'), [file])
    await fireEvent.click(screen.getByRole('button', { name: 'Send' }))

    await waitFor(() => {
      expect(fetchStub).toHaveBeenCalledTimes(1)
    })
    const [url, init] = vi.mocked(fetchStub).mock.calls[0] as unknown as [string, RequestInit]
    expect(url).toBe('/api/v1/wishes/7/picture')
    expect((init.body as FormData).get('picture')).toBe(file)
    expect((init.headers as Record<string, string>)['X-CSRF-Token']).toBe('token-42')
  })

  it('asks for a file before it sends anything', async () => {
    const fetchStub = vi.fn() as unknown as typeof globalThis.fetch
    render(uploadForm(fetchStub))

    await fireEvent.click(screen.getByRole('button', { name: 'Send' }))

    expect(await screen.findByText('Please choose a picture.')).toBeInTheDocument()
    expect(fetchStub).not.toHaveBeenCalled()
  })

  it('lets go of the refusal when the form resets with a null model', async () => {
    let reset: (() => void) | undefined
    render(
      defineComponent({
        setup() {
          const form = useForm<{ picture: File | null }>({
            initial: { picture: null },
            submit: () => undefined,
          })
          reset = form.reset
          return () =>
            h(
              GovueField,
              { label: 'Picture', error: form.errorOf('picture') },
              {
                default: () =>
                  h(GovueFileInput, {
                    accept: 'image/png',
                    modelValue: form.values.picture,
                    'onUpdate:modelValue': (file: File | null) => (form.values.picture = file),
                  }),
              },
            )
        },
      }),
    )
    await choose(screen.getByLabelText('Picture'), [
      new File(['x'], 'notes.pdf', { type: 'application/pdf' }),
    ])
    expect(screen.getByRole('alert')).toBeInTheDocument()

    expect(() => reset?.()).not.toThrow()

    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument())
    expect(screen.getByLabelText('Picture')).not.toHaveAttribute('aria-invalid')
  })

  it('shows a refusal of the server under the field', async () => {
    const fetchStub = vi.fn(() =>
      Promise.resolve(
        new Response(
          JSON.stringify({
            error: {
              code: 'request_too_large',
              message: 'Too large.',
              details: { picture: 'The server takes pictures up to 1 MB.' },
            },
          }),
          { status: 413, headers: { 'Content-Type': 'application/json' } },
        ),
      ),
    ) as unknown as typeof globalThis.fetch
    render(uploadForm(fetchStub))

    await choose(screen.getByLabelText('Picture'), [pngFile()])
    await fireEvent.click(screen.getByRole('button', { name: 'Send' }))

    expect(await screen.findByText('The server takes pictures up to 1 MB.')).toBeInTheDocument()
    expect(screen.getByLabelText('Picture')).toHaveAttribute('aria-invalid', 'true')
  })
})
