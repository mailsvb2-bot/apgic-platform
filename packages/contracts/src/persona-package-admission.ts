// Owner-bound, advisory package admission; never an entitlement or balance writer.
export type PersonaAdmission={package_required:boolean;identity_id?:string;policy_version:string;available_units:number};
export function requirePersonaAdmission(raw:unknown):PersonaAdmission{
 const a=raw as PersonaAdmission;
 if(!a||typeof a.package_required!=="boolean"||typeof a.policy_version!=="string"||!a.policy_version||
  !Number.isSafeInteger(a.available_units)||a.available_units<0||
  (a.identity_id!==undefined&&!/^[a-f0-9-]{36}$/i.test(a.identity_id))||
  (!a.package_required&&(a.identity_id!==undefined||a.available_units!==0))||
  (a.package_required&&!a.identity_id&&a.available_units!==0))throw Error("PERSONA_ADMISSION_INVALID");
 return a;
}
export function personaPackageHeaders(a:PersonaAdmission):Record<string,string>{
 if(!a.package_required)return {};
 if(!a.identity_id)throw Error("PERSONA_PACKAGE_CONTEXT_CHANGED");
 return {"X-Persona-Package-Identity":a.identity_id,"X-Persona-Package-Policy":a.policy_version,"X-Persona-Package-Consent":"consume-one"};
}
