import BookingCalendarExport from "../../../../src/booking-calendar-export";

export default async function Page({params}:{params:Promise<{id:string}>}){
 const {id}=await params;
 return <BookingCalendarExport key={id} bookingID={id}/>;
}
