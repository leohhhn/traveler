import { startDelete, startImport, startTripForm } from "./forms";
import { startGlobe } from "./globe";
import { report } from "./toast";

const globe = document.getElementById("globe");
if (globe) startGlobe(globe).catch(report);

const tripForm = document.querySelector<HTMLFormElement>("#trip-form");
if (tripForm) startTripForm(tripForm);

const deleteButton = document.querySelector<HTMLButtonElement>("#delete-trip");
if (deleteButton) startDelete(deleteButton);

const importInput = document.querySelector<HTMLInputElement>("#import-file");
if (importInput) startImport(importInput);
