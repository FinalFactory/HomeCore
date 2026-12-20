export function passkeysSupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    window.isSecureContext &&
    typeof window.PublicKeyCredential !== 'undefined' &&
    typeof navigator.credentials?.create === 'function'
  );
}

function fromBase64Url(input: string): Uint8Array<ArrayBuffer> {
  const padded = input.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (input.length % 4)) % 4);
  const bin = atob(padded);
  const buf = new ArrayBuffer(bin.length);
  const bytes = new Uint8Array(buf);
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
  return bytes;
}

function toBase64Url(buf: ArrayBuffer): string {
  const bytes = new Uint8Array(buf);
  let bin = '';
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

type RawCreationOptions = {
  publicKey: Omit<PublicKeyCredentialCreationOptions, 'challenge' | 'user' | 'excludeCredentials'> & {
    challenge: string;
    user: Omit<PublicKeyCredentialUserEntity, 'id'> & { id: string };
    excludeCredentials?: (Omit<PublicKeyCredentialDescriptor, 'id'> & { id: string })[];
  };
};

type RawRequestOptions = {
  publicKey: Omit<PublicKeyCredentialRequestOptions, 'challenge' | 'allowCredentials'> & {
    challenge: string;
    allowCredentials?: (Omit<PublicKeyCredentialDescriptor, 'id'> & { id: string })[];
  };
};

export async function createPasskey(raw: RawCreationOptions): Promise<Record<string, unknown>> {
  if (!passkeysSupported()) {
    throw new Error('Passkeys require HTTPS (or localhost) and a WebAuthn-capable browser.');
  }
  const pk = raw.publicKey;
  const publicKey: PublicKeyCredentialCreationOptions = {
    ...pk,
    challenge: fromBase64Url(pk.challenge),
    user: { ...pk.user, id: fromBase64Url(pk.user.id) },
    excludeCredentials: pk.excludeCredentials?.map((c) => ({ ...c, id: fromBase64Url(c.id) })),
  };
  let cred: Credential | null;
  try {
    cred = await navigator.credentials.create({ publicKey });
  } catch (err) {
    if (err instanceof DOMException && err.name === 'NotAllowedError') {
      throw new Error('Passkey creation was cancelled or timed out.');
    }
    throw err;
  }
  if (!cred || cred.type !== 'public-key') {
    throw new Error('No passkey credential returned by authenticator.');
  }
  const pkCred = cred as PublicKeyCredential;
  const resp = pkCred.response as AuthenticatorAttestationResponse;
  return {
    id: pkCred.id,
    rawId: toBase64Url(pkCred.rawId),
    type: pkCred.type,
    authenticatorAttachment: pkCred.authenticatorAttachment ?? undefined,
    clientExtensionResults: pkCred.getClientExtensionResults?.() ?? {},
    response: {
      attestationObject: toBase64Url(resp.attestationObject),
      clientDataJSON: toBase64Url(resp.clientDataJSON),
      transports: typeof resp.getTransports === 'function' ? resp.getTransports() : undefined,
    },
  };
}

export async function getPasskey(raw: RawRequestOptions): Promise<Record<string, unknown>> {
  if (!passkeysSupported()) {
    throw new Error('Passkeys require HTTPS (or localhost) and a WebAuthn-capable browser.');
  }
  const pk = raw.publicKey;
  const publicKey: PublicKeyCredentialRequestOptions = {
    ...pk,
    challenge: fromBase64Url(pk.challenge),
    allowCredentials: pk.allowCredentials?.map((c) => ({ ...c, id: fromBase64Url(c.id) })),
  };
  let cred: Credential | null;
  try {
    cred = await navigator.credentials.get({ publicKey });
  } catch (err) {
    if (err instanceof DOMException && err.name === 'NotAllowedError') {
      throw new Error('Passkey sign-in was cancelled or timed out.');
    }
    throw err;
  }
  if (!cred || cred.type !== 'public-key') {
    throw new Error('No passkey assertion returned by authenticator.');
  }
  const pkCred = cred as PublicKeyCredential;
  const resp = pkCred.response as AuthenticatorAssertionResponse;
  return {
    id: pkCred.id,
    rawId: toBase64Url(pkCred.rawId),
    type: pkCred.type,
    authenticatorAttachment: pkCred.authenticatorAttachment ?? undefined,
    clientExtensionResults: pkCred.getClientExtensionResults?.() ?? {},
    response: {
      authenticatorData: toBase64Url(resp.authenticatorData),
      clientDataJSON: toBase64Url(resp.clientDataJSON),
      signature: toBase64Url(resp.signature),
      userHandle: resp.userHandle ? toBase64Url(resp.userHandle) : null,
    },
  };
}
