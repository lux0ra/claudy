import { api } from './api';

export function isWebAuthnSupported(): boolean {
  return (
    typeof window !== 'undefined' &&
    window.isSecureContext === true &&
    typeof window.PublicKeyCredential !== 'undefined' &&
    typeof navigator !== 'undefined' &&
    typeof navigator.credentials !== 'undefined'
  );
}

function base64urlToBytes(str: string): Uint8Array<ArrayBuffer> {
  const pad = '='.repeat((4 - (str.length % 4)) % 4);
  const b64 = (str + pad).replace(/-/g, '+').replace(/_/g, '/');
  const bin = atob(b64);
  const buf = new ArrayBuffer(bin.length);
  const out = new Uint8Array(buf);
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i);
  return out;
}

function bytesToBase64url(buf: ArrayBuffer | Uint8Array): string {
  const bytes = buf instanceof Uint8Array ? buf : new Uint8Array(buf);
  let bin = '';
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i]);
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

export async function registerPasskey(name: string) {
  const begin = await api.passkeyRegisterBegin();
  const pk = begin.publicKey;
  const creationOptions: PublicKeyCredentialCreationOptions = {
    challenge: base64urlToBytes(pk.challenge),
    rp: pk.rp,
    user: {
      id: base64urlToBytes(pk.user.id),
      name: pk.user.name,
      displayName: pk.user.displayName,
    },
    pubKeyCredParams: pk.pubKeyCredParams,
    timeout: pk.timeout,
    attestation: pk.attestation as AttestationConveyancePreference,
    authenticatorSelection: pk.authenticatorSelection as AuthenticatorSelectionCriteria,
    excludeCredentials: (pk.excludeCredentials || []).map((c) => ({
      type: 'public-key' as const,
      id: base64urlToBytes(c.id),
    })),
  };

  const cred = (await navigator.credentials.create({
    publicKey: creationOptions,
  })) as PublicKeyCredential | null;
  if (!cred) {
    throw new Error('Passkey creation cancelled');
  }
  const resp = cred.response as AuthenticatorAttestationResponse;
  const transports = typeof resp.getTransports === 'function' ? resp.getTransports() : [];

  return api.passkeyRegisterFinish({
    challenge_token: begin.challenge_token,
    name: name.trim() || 'Passkey',
    client_data_json: bytesToBase64url(resp.clientDataJSON),
    attestation_object: bytesToBase64url(resp.attestationObject),
    transports,
  });
}

export async function loginWithPasskey(username?: string) {
  const begin = await api.passkeyLoginBegin(username);
  const pk = begin.publicKey;
  const requestOptions: PublicKeyCredentialRequestOptions = {
    challenge: base64urlToBytes(pk.challenge),
    rpId: pk.rpId,
    timeout: pk.timeout,
    userVerification: pk.userVerification as UserVerificationRequirement,
    allowCredentials: (pk.allowCredentials || []).map((c) => ({
      type: 'public-key' as const,
      id: base64urlToBytes(c.id),
    })),
  };

  const cred = (await navigator.credentials.get({
    publicKey: requestOptions,
  })) as PublicKeyCredential | null;
  if (!cred) {
    throw new Error('Passkey sign-in cancelled');
  }
  const resp = cred.response as AuthenticatorAssertionResponse;

  return api.passkeyLoginFinish({
    challenge_token: begin.challenge_token,
    credential_id: bytesToBase64url(cred.rawId),
    client_data_json: bytesToBase64url(resp.clientDataJSON),
    authenticator_data: bytesToBase64url(resp.authenticatorData),
    signature: bytesToBase64url(resp.signature),
  });
}
