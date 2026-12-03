//! 与公共核心打交道的部分：RPC、接口、文案、图标、颜色、字体度量、数据结构、全局状态、资源计数。

pub mod api;
pub mod ctx;
pub mod icons;
pub mod metrics;
pub mod model;
pub mod palette;
pub mod rescount;
pub mod rpc;
pub mod strings;
pub mod utf16;

pub use strings::tr;
