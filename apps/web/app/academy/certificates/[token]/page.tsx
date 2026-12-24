import type {Metadata} from "next";
import {academyCertificateVerificationAPI,academyPublicCertificateValid,type AcademyPublicCertificate} from "../../../../../../packages/contracts/src/academy-completion";

export const dynamic="force-dynamic";
export const metadata:Metadata={
 title:"Проверка сертификата APGIC",
 robots:{index:false,follow:false,nocache:true},
 referrer:"no-referrer",
};

export default async function CertificateVerificationPage({params}:{params:Promise<{token:string}>}){
 const {token}=await params;
 const path=academyCertificateVerificationAPI(token);
 let certificate:AcademyPublicCertificate|null=null;
 let missing=!path;
 if(path){
  try{
   const origin=process.env.APGIC_API_ORIGIN??"http://127.0.0.1:43111";
   const response=await fetch(new URL(path,origin),{
    credentials:"omit",cache:"no-store",redirect:"error",signal:AbortSignal.timeout(5000),
   });
   missing=response.status===404;
   if(response.ok){
    const value:unknown=await response.json();
    if(academyPublicCertificateValid(value))certificate=value;
   }
  }catch{/* A transport failure is never a successful verification. */}
 }
 return <main className="shell">
  <header className="nav"><a href="/academy">APGIC Академия</a></header>
  <section className="panel" aria-labelledby="verification-title">
   <h1 id="verification-title">Проверка сертификата обучения</h1>
   {certificate?<div>
    <p role="status">{certificate.state==="ACTIVE"?"Сертификат действует":"Сертификат отозван"}</p>
    <h2>{certificate.course_title}</h2>
    <dl><dt>Версия курса</dt><dd>{certificate.course_version}</dd>
     <dt>Дата выдачи (UTC)</dt><dd>{new Intl.DateTimeFormat("ru-RU",{dateStyle:"long",timeZone:"UTC"}).format(new Date(certificate.issued_at))}</dd>
     <dt>Профессиональная квалификация</dt><dd>Не присвоена этим сертификатом.</dd></dl>
    <p>Публичная проверка подтверждает учебный документ, а не личность учащегося, право на консультации или доступ к урокам.</p>
   </div>:<p role="alert">{missing?"Сертификат не найден. Проверьте ссылку.":"Проверка временно недоступна. Обновите страницу позднее."}</p>}
   <a href="/academy">Перейти в Академию</a>
  </section>
 </main>;
}
