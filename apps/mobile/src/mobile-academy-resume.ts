import {academyEnrollmentPagePath,requireAcademyEnrollmentPage,type EnrollmentPage,type ResumeEnrollment} from "../../../packages/contracts/src/academy-enrollment-resume.ts";
export type AcademyResumeRead=(path:string,headers?:Record<string,string>,signal?:AbortSignal)=>Promise<unknown>;
export async function readNativeAcademyEnrollmentPage<E extends ResumeEnrollment>(read:AcademyResumeRead,after="",selected="",owner?:string,signal?:AbortSignal):Promise<EnrollmentPage<E>>{
 return requireAcademyEnrollmentPage<E>(await read(academyEnrollmentPagePath(after,selected),owner?{"X-Academy-Identity":owner}:undefined,signal),owner,selected||undefined);
}
