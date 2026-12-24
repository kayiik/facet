// The Review Room's knob drawer loads Tweakpane as an ES module; this shim
// exposes its Pane on window for the App's classic script. Tweakpane is MIT
// licensed; see tweakpane.LICENSE.txt beside this file.
import { Pane } from "./tweakpane.min.js";

window.Tweakpane = { Pane };
