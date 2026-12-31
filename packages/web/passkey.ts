import { b64, challenge, type Purpose } from "./core";

export interface Assertion {
  credential_id: string;
  authenticator_data: string;
  client_data_json: string;
  signature: string;
}

function explain(e: unknown): Error {
  const name = e instanceof DOMException ? e.name : "";
  if (name === "NotAllowedError") return new Error("The passkey prompt was closed or timed out. Try again.");
  if (name === "InvalidStateError") return new Error("This device already has a passkey here.");
  return e instanceof Error ? e : new Error("The passkey could not be used.");
}

export async function createPasskey(o: { rpId: string; rpName: string; person: string; name: string; site: string; nonce: string }) {
  const cred = (await navigator.credentials.create({
    publicKey: {
      rp: { id: o.rpId, name: o.rpName },
      user: { id: new TextEncoder().encode(`${o.person}:${o.site}`), name: o.name, displayName: o.name },
      challenge: await challenge("enrol", o.nonce),
      pubKeyCredParams: [{ type: "public-key", alg: -7 }, { type: "public-key", alg: -257 }],
      authenticatorSelection: { residentKey: "required", userVerification: "required" },
      attestation: "none",
      timeout: 120_000,
    },
  }).catch((e) => { throw explain(e); })) as PublicKeyCredential | null;
  const r = cred?.response as AuthenticatorAttestationResponse | undefined;
  const key = r?.getPublicKey();
  if (!cred || !r || !key) throw new Error("This browser could not create a compatible passkey.");
  const assertion: Assertion = { credential_id: b64(cred.rawId), authenticator_data: b64(r.getAuthenticatorData()), client_data_json: b64(r.clientDataJSON), signature: "" };
  return { public_key: b64(key), assertion };
}

export async function signWithPasskey(rpId: string, purpose: Purpose, value: string): Promise<Assertion> {
  const cred = (await navigator.credentials.get({
    publicKey: { rpId, challenge: await challenge(purpose, value), userVerification: "required", timeout: 120_000 },
  }).catch((e) => { throw explain(e); })) as PublicKeyCredential | null;
  if (!cred) throw new Error("No passkey was used.");
  const r = cred.response as AuthenticatorAssertionResponse;
  return { credential_id: b64(cred.rawId), authenticator_data: b64(r.authenticatorData), client_data_json: b64(r.clientDataJSON), signature: b64(r.signature) };
}
