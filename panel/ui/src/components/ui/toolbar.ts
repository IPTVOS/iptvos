import { createContext, useContext } from 'react';

/**
 * Inside a list's Toolbar every control is as high as a field (36 px, #149): a small
 * Segmented or Button there takes the default size, so filters, search and buttons line up.
 */
export const ToolbarContext = createContext(false);
export const useInToolbar = () => useContext(ToolbarContext);
