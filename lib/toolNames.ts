// The server passes on the model's spelling of a tool's name
// (createItineraryItems, web-search), so names are compared by their letters.
export const toolLetters = (name: string) => name.toLowerCase().replace(/[^a-z]/g, "");
